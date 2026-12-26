package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	SessionCookieName = "lanpilot_session"
	SessionTTL        = 30 * 24 * time.Hour
	minSessionSecret  = 16
	loginRateWindow   = time.Minute
	maxLoginFailures  = 10
)

// RevocationStore persists revoked session tokens across daemon restarts.
type RevocationStore interface {
	RevokeSession(token string, expiresAt time.Time) error
	IsSessionRevoked(token string, now time.Time) bool
}

// Manager provides password auth with HMAC-signed HttpOnly cookies, optional API token,
// SQLite-backed logout revocation, and per-client-IP login rate limiting.
type Manager struct {
	password string
	apiToken string
	secret   []byte
	store    RevocationStore
	public   map[string]bool

	mu        sync.Mutex
	failures  map[string][]time.Time // client IP -> timestamps
	memRevoke map[string]int64       // fallback when store is nil (unit tests)
}

func NewManager(password, apiToken string, sessionSecret []byte, store RevocationStore, publicPaths ...string) (*Manager, error) {
	secret := sessionSecret
	if len(secret) == 0 {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return nil, fmt.Errorf("generate session secret: %w", err)
		}
	} else if len(secret) < minSessionSecret {
		return nil, fmt.Errorf("AUTH_SESSION_SECRET must be at least %d bytes", minSessionSecret)
	}
	pub := make(map[string]bool, len(publicPaths))
	for _, p := range publicPaths {
		pub[p] = true
	}
	return &Manager{
		password:  password,
		apiToken:  strings.TrimSpace(apiToken),
		secret:    secret,
		store:     store,
		public:    pub,
		failures:  make(map[string][]time.Time),
		memRevoke: make(map[string]int64),
	}, nil
}

func (m *Manager) Enabled() bool {
	return m != nil && m.password != ""
}

func (m *Manager) VerifyPassword(candidate string) bool {
	if !m.Enabled() {
		return true
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(m.password)) == 1
}

func (m *Manager) VerifyAPIToken(candidate string) bool {
	if m == nil || m.apiToken == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(m.apiToken)) == 1
}

// ClientIPFromHeaders extracts a client key for per-IP rate limiting.
func ClientIPFromHeaders(hdr http.Header, remoteAddr string) string {
	if xff := strings.TrimSpace(hdr.Get("X-Forwarded-For")); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		if ip := strings.TrimSpace(first); ip != "" {
			return ip
		}
	}
	if xri := strings.TrimSpace(hdr.Get("X-Real-IP")); xri != "" {
		return xri
	}
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil && host != "" {
		return host
	}
	if remoteAddr != "" {
		return remoteAddr
	}
	return "unknown"
}

func (m *Manager) AllowLoginAttempt(clientKey string, now time.Time) bool {
	if clientKey == "" {
		clientKey = "unknown"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cutoff := now.Add(-loginRateWindow)
	list := m.failures[clientKey]
	kept := list[:0]
	for _, ts := range list {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) == 0 {
		delete(m.failures, clientKey)
	} else {
		m.failures[clientKey] = kept
	}
	return len(kept) < maxLoginFailures
}

func (m *Manager) RecordLoginFailure(clientKey string, now time.Time) {
	if clientKey == "" {
		clientKey = "unknown"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// Bound map size against spoofed headers.
	if len(m.failures) > 1024 {
		cutoff := now.Add(-loginRateWindow)
		for k, list := range m.failures {
			if len(list) == 0 || !list[len(list)-1].After(cutoff) {
				delete(m.failures, k)
			}
		}
	}
	m.failures[clientKey] = append(m.failures[clientKey], now)
}

func (m *Manager) CreateSessionToken(now time.Time) (string, error) {
	exp := now.Add(SessionTTL).Unix()
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("generate session nonce: %w", err)
	}
	payload := fmt.Sprintf("%d:%s", exp, hex.EncodeToString(nonce))
	sig := m.sign(payload)
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func (m *Manager) RevokeSessionToken(token string, now time.Time) {
	expUnix, ok := m.parseValidTokenExpiry(token, now)
	if !ok {
		return
	}
	if m.store != nil {
		_ = m.store.RevokeSession(token, time.Unix(expUnix, 0))
		return
	}
	m.mu.Lock()
	for tok, exp := range m.memRevoke {
		if now.Unix() >= exp {
			delete(m.memRevoke, tok)
		}
	}
	m.memRevoke[token] = expUnix
	m.mu.Unlock()
}

func (m *Manager) parseValidTokenExpiry(token string, now time.Time) (int64, bool) {
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return 0, false
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return 0, false
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0, false
	}
	payload := string(payloadBytes)
	if !hmac.Equal(sigBytes, m.sign(payload)) {
		return 0, false
	}
	expStr, _, ok := strings.Cut(payload, ":")
	if !ok {
		return 0, false
	}
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || now.Unix() >= expUnix {
		return 0, false
	}
	return expUnix, true
}

func (m *Manager) VerifySessionToken(token string, now time.Time) bool {
	if !m.Enabled() {
		return true
	}
	if _, ok := m.parseValidTokenExpiry(token, now); !ok {
		return false
	}
	if m.store != nil {
		return !m.store.IsSessionRevoked(token, now)
	}
	m.mu.Lock()
	_, revoked := m.memRevoke[token]
	m.mu.Unlock()
	return !revoked
}

func (m *Manager) sign(payload string) []byte {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}

func (m *Manager) SessionTokenFromHeaders(hdr http.Header) string {
	for _, cVal := range hdr.Values("Cookie") {
		for _, part := range strings.Split(cVal, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
			if ok && k == SessionCookieName && v != "" {
				return v
			}
		}
	}
	return ""
}

func (m *Manager) IsHeadersAuthenticated(hdr http.Header) bool {
	if !m.Enabled() {
		return true
	}
	if authz := hdr.Get("Authorization"); strings.HasPrefix(authz, "Bearer ") {
		if m.VerifyAPIToken(strings.TrimPrefix(authz, "Bearer ")) {
			return true
		}
	}
	if tok := m.SessionTokenFromHeaders(hdr); tok != "" {
		if m.VerifySessionToken(tok, time.Now()) {
			return true
		}
	}
	return false
}

func FormatSessionCookie(value string, maxAge int, secure bool) string {
	return (&http.Cookie{
		Name:     SessionCookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	}).String()
}

// WrapHTTP enforces auth on all routes except OPTIONS and configured public RPC paths.
func (m *Manager) WrapHTTP(next http.Handler) http.Handler {
	if !m.Enabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions || m.public[r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}
		if !m.IsHeadersAuthenticated(r.Header) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":"unauthenticated","message":"authentication required"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}
