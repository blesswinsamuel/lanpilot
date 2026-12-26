package api

import (
	"context"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	lanpilotv1 "github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1"
	"github.com/blesswinsamuel/lanpilot/internal/auth"
)

func (s *LanpilotService) GetAuthStatus(
	ctx context.Context,
	req *connect.Request[lanpilotv1.GetAuthStatusRequest],
) (*connect.Response[lanpilotv1.GetAuthStatusResponse], error) {
	enabled := s.d.Auth != nil && s.d.Auth.Enabled()
	authenticated := !enabled
	if enabled {
		authenticated = s.d.Auth.IsHeadersAuthenticated(req.Header())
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
	if s.d.Auth == nil || !s.d.Auth.Enabled() {
		return connect.NewResponse(&lanpilotv1.LoginResponse{Success: true}), nil
	}
	now := time.Now()
	clientKey := auth.ClientIPFromHeaders(req.Header(), req.Peer().Addr)
	if !s.d.Auth.AllowLoginAttempt(clientKey, now) {
		return nil, connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("too many failed login attempts; try again later"))
	}
	if !s.d.Auth.VerifyPassword(req.Msg.Password) {
		s.d.Auth.RecordLoginFailure(clientKey, now)
		return connect.NewResponse(&lanpilotv1.LoginResponse{
			Success:      false,
			ErrorMessage: "Invalid password",
		}), nil
	}
	tok, err := s.d.Auth.CreateSessionToken(now)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("create session: %w", err))
	}
	res := connect.NewResponse(&lanpilotv1.LoginResponse{Success: true})
	secure := strings.EqualFold(req.Header().Get("X-Forwarded-Proto"), "https")
	res.Header().Add("Set-Cookie", auth.FormatSessionCookie(tok, int(auth.SessionTTL.Seconds()), secure))
	return res, nil
}

func (s *LanpilotService) Logout(
	ctx context.Context,
	req *connect.Request[lanpilotv1.LogoutRequest],
) (*connect.Response[lanpilotv1.LogoutResponse], error) {
	if s.d.Auth != nil && s.d.Auth.Enabled() {
		if tok := s.d.Auth.SessionTokenFromHeaders(req.Header()); tok != "" {
			s.d.Auth.RevokeSessionToken(tok, time.Now())
		}
	}
	res := connect.NewResponse(&lanpilotv1.LogoutResponse{Success: true})
	secure := strings.EqualFold(req.Header().Get("X-Forwarded-Proto"), "https")
	res.Header().Add("Set-Cookie", auth.FormatSessionCookie("", -1, secure))
	return res, nil
}
