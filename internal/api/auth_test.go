package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAuthManager(t *testing.T) {
	auth, err := NewAuthManager("super-secret", "", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatalf("NewAuthManager failed: %v", err)
	}
	if !auth.Enabled() {
		t.Fatalf("expected auth enabled")
	}
	if !auth.VerifyPassword("super-secret") || auth.VerifyPassword("wrong") {
		t.Fatalf("password verification mismatch")
	}

	now := time.Now()
	tok := auth.CreateSessionToken(now)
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

	// Authenticated via cookie -> 200
	reqCookie := httptest.NewRequest(http.MethodPost, "/lanpilot.v1.LanpilotService/ListDevices", nil)
	reqCookie.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	recCookie := httptest.NewRecorder()
	handler.ServeHTTP(recCookie, reqCookie)
	if recCookie.Code != http.StatusOK {
		t.Errorf("expected 200 with cookie, got %d", recCookie.Code)
	}

	// Authenticated via Bearer password -> 200
	reqBearer := httptest.NewRequest(http.MethodPost, "/lanpilot.v1.LanpilotService/ListDevices", nil)
	reqBearer.Header.Set("Authorization", "Bearer super-secret")
	recBearer := httptest.NewRecorder()
	handler.ServeHTTP(recBearer, reqBearer)
	if recBearer.Code != http.StatusOK {
		t.Errorf("expected 200 with bearer, got %d", recBearer.Code)
	}
}
