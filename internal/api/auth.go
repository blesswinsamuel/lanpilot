package api

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1/lanpilotv1connect"
)

const (
	sessionCookieName  = "lanpilot_session"
	sessionTTL         = 30 * 24 * time.Hour
	minSessionSecret   = 16
	loginRateWindow    = time.Minute
	maxLoginFailures   = 10
)

// AuthManager provides password-based session auth backed by signed HttpOnly cookies,
// with optional separate bearer API token, token revocation on logout, and login rate limiting.
type AuthManager struct {
	password string
	apiToken string
	secret   []byte

	mu       sync.Mutex
	revoked  map[string]int64 // token -> expiry unix
	failures []time.Time
}

// NewAuthManager creates an AuthManager from AUTH_PASSWORD / AUTH_PASSWORD_FILE and AUTH_SESSION_SECRET.
func NewAuthManager(password, passwordFile string, sessionSecret []byte) (*AuthManager, error) {
	pw := password
	if pw == "" && passwordFile != "" {
		data, err := os.ReadFile(passwordFile)
		if err != nil {
			return nil, fmt.Errorf("read AUTH_PASSWORD_FILE %q: %w", passwordFile, err)
		}
		pw = strings.TrimSpace(string(data))
		if pw == "" {
			return nil, fmt.Errorf("AUTH_PASSWORD_FILE %q is empty", passwordFile)
		}
	}

	secret := sessionSecret
	if len(secret) == 0 {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return nil, fmt.Errorf("generate session secret: %w", err)
		}
	} else if len(secret) < minSessionSecret {
		return nil, fmt.Errorf("AUTH_SESSION_SECRET must be at least %d bytes", minSessionSecret)
	}

	return &AuthManager{
		password: pw,
		secret:   secret,
		revoked:  make(map[string]int64),
	}, nil
}

// SetAPIToken configures an optional dedicated bearer token separate from the login password.
func (a *AuthManager) SetAPIToken(token string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.apiToken = strings.TrimSpace(token)
	a.mu.Unlock()
}

func (a *AuthManager) Enabled() bool {
	return a != nil && a.password != ""
}

func (a *AuthManager) VerifyPassword(candidate string) bool {
	if !a.Enabled() {
		return true
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(a.password)) == 1
}

func (a *AuthManager) VerifyAPIToken(candidate string) bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	tok := a.apiToken
	a.mu.Unlock()
	if tok == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(tok)) == 1
}

func (a *AuthManager) AllowLoginAttempt(now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cutoff := now.Add(-loginRateWindow)
	kept := a.failures[:0]
	for _, ts := range a.failures {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	a.failures = kept
	return len(a.failures) < maxLoginFailures
}

func (a *AuthManager) RecordLoginFailure(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.failures = append(a.failures, now)
}

func (a *AuthManager) CreateSessionToken(now time.Time) (string, error) {
	exp := now.Add(sessionTTL).Unix()
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("generate session nonce: %w", err)
	}
	payload := fmt.Sprintf("%d:%s", exp, hex.EncodeToString(nonce))
	sig := a.sign(payload)
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func (a *AuthManager) RevokeSessionToken(token string, now time.Time) {
	if token == "" {
		return
	}
	expUnix, ok := a.parseValidTokenExpiry(token, now)
	if !ok {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for tok, exp := range a.revoked {
		if now.Unix() >= exp {
			delete(a.revoked, tok)
		}
	}
	a.revoked[token] = expUnix
}

func (a *AuthManager) parseValidTokenExpiry(token string, now time.Time) (int64, bool) {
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
	expectedSig := a.sign(payload)
	if !hmac.Equal(sigBytes, expectedSig) {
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

func (a *AuthManager) VerifySessionToken(token string, now time.Time) bool {
	if !a.Enabled() {
		return true
	}
	if _, ok := a.parseValidTokenExpiry(token, now); !ok {
		return false
	}
	a.mu.Lock()
	_, revoked := a.revoked[token]
	a.mu.Unlock()
	return !revoked
}

func (a *AuthManager) sign(payload string) []byte {
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}

func (a *AuthManager) sessionTokenFromHeaders(hdr http.Header) string {
	for _, cVal := range hdr.Values("Cookie") {
		for _, part := range strings.Split(cVal, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
			if ok && k == sessionCookieName && v != "" {
				return v
			}
		}
	}
	return ""
}

func (a *AuthManager) IsHeadersAuthenticated(hdr http.Header) bool {
	if !a.Enabled() {
		return true
	}
	if authz := hdr.Get("Authorization"); strings.HasPrefix(authz, "Bearer ") {
		if a.VerifyAPIToken(strings.TrimPrefix(authz, "Bearer ")) {
			return true
		}
	}
	if tok := a.sessionTokenFromHeaders(hdr); tok != "" {
		if a.VerifySessionToken(tok, time.Now()) {
			return true
		}
	}
	return false
}

func (a *AuthManager) IsRequestAuthenticated(r *http.Request) bool {
	return a.IsHeadersAuthenticated(r.Header)
}

func formatSessionCookie(value string, maxAge int, secure bool) string {
	c := &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	}
	return c.String()
}

// WrapHTTP enforces auth on all Connect-RPC endpoints except public auth endpoints.
func (a *AuthManager) WrapHTTP(next http.Handler) http.Handler {
	if !a.Enabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if r.Method == http.MethodOptions ||
			p == lanpilotv1connect.LanpilotServiceGetAuthStatusProcedure ||
			p == lanpilotv1connect.LanpilotServiceLoginProcedure ||
			p == lanpilotv1connect.LanpilotServiceLogoutProcedure {
			next.ServeHTTP(w, r)
			return
		}
		if !a.IsRequestAuthenticated(r) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":"unauthenticated","message":"authentication required"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}
