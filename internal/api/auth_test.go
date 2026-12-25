package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAuthManager(t *testing.T) {
	auth, err := NewAuthManager("super-secret", "", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatalf("NewAuthManager failed: %v", err)
	}
	auth.SetAPIToken("dedicated-api-token")
	if !auth.Enabled() {
		t.Fatalf("expected auth enabled")
	}
	if !auth.VerifyPassword("super-secret") || auth.VerifyPassword("wrong") {
		t.Fatalf("password verification mismatch")
	}

	now := time.Now()
	tok, err := auth.CreateSessionToken(now)
	if err != nil {
		t.Fatalf("CreateSessionToken failed: %v", err)
	}
	if !auth.VerifySessionToken(tok, now.Add(time.Hour)) {
		t.Errorf("expected valid token")
	}
	if auth.VerifySessionToken(tok, now.Add(31*24*time.Hour)) {
		t.Errorf("expected expired token rejected")
	}
	if auth.VerifySessionToken(tok+"x", now) {
		t.Errorf("expected tampered token rejected")
	}

	handler := auth.WrapHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Unauthenticated request to protected RPC -> 401
	req := httptest.NewRequest(http.MethodPost, "/lanpilot.v1.LanpilotService/ListDevices", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", rec.Code)
	}

	// Unauthenticated request to Login -> 200
	reqLogin := httptest.NewRequest(http.MethodPost, "/lanpilot.v1.LanpilotService/Login", nil)
	recLogin := httptest.NewRecorder()
	handler.ServeHTTP(recLogin, reqLogin)
	if recLogin.Code != http.StatusOK {
		t.Errorf("expected 200 on Login, got %d", recLogin.Code)
	}

	// Spoofed path ending in /Login must still require auth
	reqSpoof := httptest.NewRequest(http.MethodPost, "/evil/Login", nil)
	recSpoof := httptest.NewRecorder()
	handler.ServeHTTP(recSpoof, reqSpoof)
	if recSpoof.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 on spoofed /Login path, got %d", recSpoof.Code)
	}

	// Multi-header Cookie (HTTP/2 style) -> 200
	reqCookie := httptest.NewRequest(http.MethodPost, "/lanpilot.v1.LanpilotService/ListDevices", nil)
	reqCookie.Header.Add("Cookie", "other=value")
	reqCookie.Header.Add("Cookie", sessionCookieName+"="+tok)
	recCookie := httptest.NewRecorder()
	handler.ServeHTTP(recCookie, reqCookie)
	if recCookie.Code != http.StatusOK {
		t.Errorf("expected 200 with multi-header cookie, got %d", recCookie.Code)
	}

	// Raw password as Bearer must be rejected
	reqPwBearer := httptest.NewRequest(http.MethodPost, "/lanpilot.v1.LanpilotService/ListDevices", nil)
	reqPwBearer.Header.Set("Authorization", "Bearer super-secret")
	recPwBearer := httptest.NewRecorder()
	handler.ServeHTTP(recPwBearer, reqPwBearer)
	if recPwBearer.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for raw password bearer token, got %d", recPwBearer.Code)
	}

	// Dedicated API token -> 200
	reqBearer := httptest.NewRequest(http.MethodPost, "/lanpilot.v1.LanpilotService/ListDevices", nil)
	reqBearer.Header.Set("Authorization", "Bearer dedicated-api-token")
	recBearer := httptest.NewRecorder()
	handler.ServeHTTP(recBearer, reqBearer)
	if recBearer.Code != http.StatusOK {
		t.Errorf("expected 200 with dedicated API token, got %d", recBearer.Code)
	}

	// Token revocation
	auth.RevokeSessionToken(tok, now)
	if auth.VerifySessionToken(tok, now.Add(time.Minute)) {
		t.Errorf("expected revoked token rejected")
	}

	// Rate limiting
	for range maxLoginFailures {
		if !auth.AllowLoginAttempt(now) {
			t.Fatal("expected attempt allowed before limit")
		}
		auth.RecordLoginFailure(now)
	}
	if auth.AllowLoginAttempt(now) {
		t.Errorf("expected login attempt blocked after max failures")
	}
	if !auth.AllowLoginAttempt(now.Add(loginRateWindow + time.Second)) {
		t.Errorf("expected login attempt allowed after window expires")
	}

	// Empty AUTH_PASSWORD_FILE must fail
	emptyFile := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(emptyFile, []byte("  \n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewAuthManager("", emptyFile, nil); err == nil {
		t.Errorf("expected error for empty AUTH_PASSWORD_FILE")
	}

	// Short session secret must fail
	if _, err := NewAuthManager("pw", "", []byte("short")); err == nil {
		t.Errorf("expected error for short AUTH_SESSION_SECRET")
	}
}
