package auth

import (
	"testing"
	"time"
)

func TestPerIPLoginRateLimit(t *testing.T) {
	mgr, err := NewManager("secret", "", nil, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	now := time.Now()
	for range maxLoginFailures {
		mgr.RecordLoginFailure("10.100.10.99", now)
	}
	if mgr.AllowLoginAttempt("10.100.10.99", now) {
		t.Fatal("expected offending IP to be rate limited")
	}
	if !mgr.AllowLoginAttempt("10.100.10.10", now) {
		t.Fatal("expected unrelated admin IP to remain allowed")
	}
}

func TestSessionTokenRoundTripAndRevocation(t *testing.T) {
	mgr, err := NewManager("secret", "", nil, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	now := time.Now()
	tok, err := mgr.CreateSessionToken(now)
	if err != nil {
		t.Fatalf("CreateSessionToken: %v", err)
	}
	if !mgr.VerifySessionToken(tok, now) {
		t.Fatal("expected newly created token to verify")
	}
	mgr.RevokeSessionToken(tok, now)
	if mgr.VerifySessionToken(tok, now) {
		t.Fatal("expected revoked token to fail verification")
	}
}
