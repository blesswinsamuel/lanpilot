package api

import (
	"context"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	lanpilotv1 "github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1"
)

func (s *LanpilotService) GetAuthStatus(
	ctx context.Context,
	req *connect.Request[lanpilotv1.GetAuthStatusRequest],
) (*connect.Response[lanpilotv1.GetAuthStatusResponse], error) {
	enabled := s.authManager != nil && s.authManager.Enabled()
	authenticated := !enabled
	if enabled {
		authenticated = s.authManager.IsHeadersAuthenticated(req.Header())
	}
	return connect.NewResponse(&lanpilotv1.GetAuthStatusResponse{
		AuthEnabled:   enabled,
		Authenticated: authenticated,
	}), nil
}

func (s *LanpilotService) Login(
	ctx context.Context,
	req *connect.Request[lanpilotv1.LoginRequest],
) (*connect.Response[lanpilotv1.LoginResponse], error) {
	if s.authManager == nil || !s.authManager.Enabled() {
		return connect.NewResponse(&lanpilotv1.LoginResponse{Success: true}), nil
	}
	now := time.Now()
	if !s.authManager.AllowLoginAttempt(now) {
		return nil, connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("too many failed login attempts; try again later"))
	}
	if !s.authManager.VerifyPassword(req.Msg.Password) {
		s.authManager.RecordLoginFailure(now)
		return connect.NewResponse(&lanpilotv1.LoginResponse{
			Success:      false,
			ErrorMessage: "Invalid password",
		}), nil
	}
	tok, err := s.authManager.CreateSessionToken(now)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("create session: %w", err))
	}
	res := connect.NewResponse(&lanpilotv1.LoginResponse{Success: true})
	secure := strings.EqualFold(req.Header().Get("X-Forwarded-Proto"), "https")
	res.Header().Add("Set-Cookie", formatSessionCookie(tok, int(sessionTTL.Seconds()), secure))
	return res, nil
}

func (s *LanpilotService) Logout(
	ctx context.Context,
	req *connect.Request[lanpilotv1.LogoutRequest],
) (*connect.Response[lanpilotv1.LogoutResponse], error) {
	if s.authManager != nil && s.authManager.Enabled() {
		if tok := s.authManager.sessionTokenFromHeaders(req.Header()); tok != "" {
			s.authManager.RevokeSessionToken(tok, time.Now())
		}
	}
	res := connect.NewResponse(&lanpilotv1.LogoutResponse{Success: true})
	secure := strings.EqualFold(req.Header().Get("X-Forwarded-Proto"), "https")
	res.Header().Add("Set-Cookie", formatSessionCookie("", -1, secure))
	return res, nil
}
