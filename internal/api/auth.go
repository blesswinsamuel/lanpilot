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
	"time"
)

const (
	sessionCookieName = "lanpilot_session"
	sessionTTL        = 30 * 24 * time.Hour
)

// AuthManager provides simple password-based session auth backed by signed HttpOnly cookies.
// When password is empty, auth is disabled (open access).
type AuthManager struct {
	password string
	secret   []byte
}

// NewAuthManager creates an AuthManager from AUTH_PASSWORD / AUTH_PASSWORD_FILE and AUTH_SESSION_SECRET.
func NewAuthManager(password, passwordFile string, sessionSecret []byte) (*AuthManager, error) {
	pw := password
	if pw == "" && passwordFile != "" {
		data, err := os.ReadFile(passwordFile)
		if err != nil {
			return nil, fmt.Errorf("read AUTH_PASSWORD_FILE %q: %w", passwordFile, err)
		}
		pw = strings.TrimRight(string(data), "\r\n")
	}

	secret := sessionSecret
	if len(secret) == 0 {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return nil, fmt.Errorf("generate session secret: %w", err)
		}
	}

	return &AuthManager{
		password: pw,
		secret:   secret,
	}, nil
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

func (a *AuthManager) CreateSessionToken(now time.Time) string {
	exp := now.Add(sessionTTL).Unix()
	nonce := make([]byte, 12)
	_, _ = rand.Read(nonce)
	payload := fmt.Sprintf("%d:%s", exp, hex.EncodeToString(nonce))
	sig := a.sign(payload)
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (a *AuthManager) VerifySessionToken(token string, now time.Time) bool {
	if !a.Enabled() {
		return true
	}
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return false
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	payload := string(payloadBytes)
	expectedSig := a.sign(payload)
	if !hmac.Equal(sigBytes, expectedSig) {
		return false
	}
	expStr, _, ok := strings.Cut(payload, ":")
	if !ok {
		return false
	}
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil {
		return false
	}
	return now.Unix() < expUnix
}

func (a *AuthManager) sign(payload string) []byte {
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}

func (a *AuthManager) IsRequestAuthenticated(r *http.Request) bool {
	if !a.Enabled() {
		return true
	}
	if authz := r.Header.Get("Authorization"); strings.HasPrefix(authz, "Bearer ") {
		token := strings.TrimPrefix(authz, "Bearer ")
		if a.VerifyPassword(token) {
			return true
		}
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		if a.VerifySessionToken(c.Value, time.Now()) {
			return true
		}
	}
	return false
}

func (a *AuthManager) SetSessionCookie(w http.ResponseWriter, r *http.Request) {
	isHTTPS := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    a.CreateSessionToken(time.Now()),
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS,
	})
}

func (a *AuthManager) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// WrapHTTP enforces auth on all Connect-RPC endpoints except public auth endpoints.
func (a *AuthManager) WrapHTTP(next http.Handler) http.Handler {
	if !a.Enabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if r.Method == http.MethodOptions ||
			strings.HasSuffix(p, "/GetAuthStatus") ||
			strings.HasSuffix(p, "/Login") ||
			strings.HasSuffix(p, "/Logout") {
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
