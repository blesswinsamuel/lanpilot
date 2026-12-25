package api

import (
	"context"

	"connectrpc.com/connect"
	lanpilotv1 "github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1"
)

func (s *LanpilotService) GetDDNSStatus(
	ctx context.Context,
	req *connect.Request[lanpilotv1.GetDDNSStatusRequest],
) (*connect.Response[lanpilotv1.GetDDNSStatusResponse], error) {
	if s.ddnsManager == nil {
		return connect.NewResponse(&lanpilotv1.GetDDNSStatusResponse{
			Enabled:         false,
			LastSyncStatus:  "disabled",
			LastSyncMessage: "DDNS is not configured",
		}), nil
	}

	st, err := s.ddnsManager.GetStatus(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	history := make([]*lanpilotv1.DDNSHistoryRecord, len(st.History))
	for i, h := range st.History {
		history[i] = &lanpilotv1.DDNSHistoryRecord{
			Id:            h.ID,
			TimestampUnix: h.Timestamp.Unix(),
			Provider:      h.Provider,
			Ipv4:          h.IPv4,
			Ipv6:          h.IPv6,
			Status:        h.Status,
			Message:       h.Message,
		}
	}

	return connect.NewResponse(&lanpilotv1.GetDDNSStatusResponse{
		Enabled:              st.Enabled,
		Provider:             st.Provider,
		Domains:              st.Domains,
		CurrentIpv4:          st.CurrentIPv4,
		CurrentIpv6:          st.CurrentIPv6,
		LastSyncUnix:         st.LastSyncUnix,
		LastSyncStatus:       st.LastSyncStatus,
		LastSyncMessage:      st.LastSyncMessage,
		CheckIntervalSeconds: st.CheckIntervalSeconds,
		History:              history,
	}), nil
}

func (s *LanpilotService) SyncDDNS(
	ctx context.Context,
	req *connect.Request[lanpilotv1.SyncDDNSRequest],
) (*connect.Response[lanpilotv1.SyncDDNSResponse], error) {
	if s.ddnsManager == nil {
		return connect.NewResponse(&lanpilotv1.SyncDDNSResponse{
			Success: false,
			Message: "DDNS is not configured",
		}), nil
	}

	res, err := s.ddnsManager.Sync(ctx, req.Msg.Force)
	if err != nil {
		s.recordAudit("sync_ddns", "ddns", "sync failed: "+err.Error())
	} else if req.Msg.Force {
		s.recordAudit("sync_ddns", "ddns", "force sync succeeded")
	} else {
		s.recordAudit("sync_ddns", "ddns", "sync succeeded")
	}

	statusRes, _ := s.GetDDNSStatus(ctx, connect.NewRequest(&lanpilotv1.GetDDNSStatusRequest{}))
	var status *lanpilotv1.GetDDNSStatusResponse
	if statusRes != nil {
		status = statusRes.Msg
	}

	if err != nil {
		return connect.NewResponse(&lanpilotv1.SyncDDNSResponse{
			Success: false,
			Message: err.Error(),
			Status:  status,
		}), nil
	}

	return connect.NewResponse(&lanpilotv1.SyncDDNSResponse{
		Success: res.Success,
		Message: res.Message,
		Status:  status,
	}), nil
}
