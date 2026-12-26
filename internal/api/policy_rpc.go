package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"connectrpc.com/connect"
	lanpilotv1 "github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1"
	"github.com/blesswinsamuel/lanpilot/internal/store"
)

func overrideToProto(ov store.DeviceOverride) *lanpilotv1.DeviceOverride {
	var expUnix int64
	if !ov.ExpiresAt.IsZero() {
		expUnix = ov.ExpiresAt.Unix()
	}
	return &lanpilotv1.DeviceOverride{
		Id:            ov.ID,
		Mac:           ov.MAC,
		Ip:            ov.IP,
		Tag:           ov.Tag,
		Action:        ov.Action,
		Reason:        ov.Reason,
		ExpiresAtUnix: expUnix,
		CreatedAtUnix: ov.CreatedAt.Unix(),
	}
}

func scheduleToProto(sc store.TagSchedule, now time.Time) *lanpilotv1.TagSchedule {
	days := make([]int32, len(sc.DaysOfWeek))
	for i, d := range sc.DaysOfWeek {
		days[i] = int32(d)
	}
	return &lanpilotv1.TagSchedule{
		Id:            sc.ID,
		Name:          sc.Name,
		TargetType:    sc.TargetType,
		TargetValue:   sc.TargetValue,
		Tag:           sc.Tag,
		Action:        sc.Action,
		DaysOfWeek:    days,
		StartTime:     sc.StartTime,
		EndTime:       sc.EndTime,
		Enabled:       sc.Enabled,
		ActiveNow:     sc.IsActiveAt(now),
		CreatedAtUnix: sc.CreatedAt.Unix(),
	}
}

func (s *LanpilotService) applyPolicyChanges() *lanpilotv1.ReloadStatus {
	if s.d.PolicyScheduler != nil {
		s.d.PolicyScheduler.Notify()
	}
	if s.d.Policy == nil {
		return nil
	}
	if err := s.d.Policy.ApplyRuntimeChanges(); err != nil {
		slog.Warn("apply runtime policy changes failed", "err", err)
	}
	return reloadStatusToProto(s.d.Policy.GetReloadStatus())
}

func (s *LanpilotService) GetRenderedConfig(
	ctx context.Context,
	req *connect.Request[lanpilotv1.GetRenderedConfigRequest],
) (*connect.Response[lanpilotv1.GetRenderedConfigResponse], error) {
	if s.d.Policy == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("policy manager not configured"))
	}
	rc := s.d.Policy.GetRenderedConfig()
	return connect.NewResponse(&lanpilotv1.GetRenderedConfigResponse{
		DevicesYaml:      rc.DevicesYAML,
		DnsmasqDhcpHosts: rc.DnsmasqDhcpHosts,
		DnsmasqHosts:     rc.DnsmasqHosts,
		DnsmasqAddresses: rc.DnsmasqAddresses,
		NftablesSets:     rc.NftablesSets,
		ReloadStatus:     reloadStatusToProto(s.d.Policy.GetReloadStatus()),
	}), nil
}

func (s *LanpilotService) ListNftablesSets(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListNftablesSetsRequest],
) (*connect.Response[lanpilotv1.ListNftablesSetsResponse], error) {
	if s.d.Policy == nil {
		return connect.NewResponse(&lanpilotv1.ListNftablesSetsResponse{}), nil
	}
	statuses := s.d.Policy.GetNftablesSetStatuses()
	out := make([]*lanpilotv1.NftablesSetStatus, len(statuses))
	for i, st := range statuses {
		out[i] = &lanpilotv1.NftablesSetStatus{
			Name:        st.Def.Name,
			Type:        st.Def.Type,
			NftTypeof:   st.Typeof,
			Tags:        st.Def.Tags,
			ExcludeTags: st.Def.ExcludeTags,
			Devices:     st.Def.Devices,
			Description: st.Def.Description,
			Elements:    st.Elements,
		}
	}
	return connect.NewResponse(&lanpilotv1.ListNftablesSetsResponse{
		Sets:         out,
		ReloadStatus: reloadStatusToProto(s.d.Policy.GetReloadStatus()),
	}), nil
}

func (s *LanpilotService) ListOverrides(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListOverridesRequest],
) (*connect.Response[lanpilotv1.ListOverridesResponse], error) {
	if s.d.Store == nil {
		return connect.NewResponse(&lanpilotv1.ListOverridesResponse{}), nil
	}
	ovs, err := s.d.Store.ListActiveOverrides(time.Now())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := make([]*lanpilotv1.DeviceOverride, len(ovs))
	for i, ov := range ovs {
		out[i] = overrideToProto(ov)
	}
	return connect.NewResponse(&lanpilotv1.ListOverridesResponse{Overrides: out}), nil
}

func (s *LanpilotService) CreateOverride(
	ctx context.Context,
	req *connect.Request[lanpilotv1.CreateOverrideRequest],
) (*connect.Response[lanpilotv1.CreateOverrideResponse], error) {
	if s.d.Store == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("store not configured"))
	}
	var expiresAt time.Time
	if req.Msg.DurationSeconds > 0 {
		expiresAt = time.Now().Add(time.Duration(req.Msg.DurationSeconds) * time.Second)
	}
	ov, err := s.d.Store.CreateOverride(store.DeviceOverride{
		MAC:       req.Msg.Mac,
		IP:        req.Msg.Ip,
		Tag:       req.Msg.Tag,
		Action:    req.Msg.Action,
		Reason:    req.Msg.Reason,
		ExpiresAt: expiresAt,
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	rs := s.applyPolicyChanges()
	target := ov.MAC
	if target == "" {
		target = ov.IP
	}
	details := fmt.Sprintf("%s tag %q", ov.Action, ov.Tag)
	if !ov.ExpiresAt.IsZero() {
		details += fmt.Sprintf(" until %s", ov.ExpiresAt.Format(time.RFC3339))
	}
	if ov.Reason != "" {
		details += fmt.Sprintf(" (%s)", ov.Reason)
	}
	s.recordAudit("create_override", target, details)
	return connect.NewResponse(&lanpilotv1.CreateOverrideResponse{
		Override:     overrideToProto(ov),
		ReloadStatus: rs,
	}), nil
}

func (s *LanpilotService) DeleteOverride(
	ctx context.Context,
	req *connect.Request[lanpilotv1.DeleteOverrideRequest],
) (*connect.Response[lanpilotv1.DeleteOverrideResponse], error) {
	if s.d.Store == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("store not configured"))
	}
	if err := s.d.Store.DeleteOverride(req.Msg.Id); err != nil {
		code := connect.CodeInternal
		if strings.Contains(err.Error(), "not found") {
			code = connect.CodeNotFound
		}
		return nil, connect.NewError(code, err)
	}
	rs := s.applyPolicyChanges()
	s.recordAudit("delete_override", fmt.Sprintf("override:%d", req.Msg.Id), "removed override")
	return connect.NewResponse(&lanpilotv1.DeleteOverrideResponse{Success: true, ReloadStatus: rs}), nil
}

func (s *LanpilotService) ListSchedules(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListSchedulesRequest],
) (*connect.Response[lanpilotv1.ListSchedulesResponse], error) {
	if s.d.Store == nil {
		return connect.NewResponse(&lanpilotv1.ListSchedulesResponse{}), nil
	}
	list, err := s.d.Store.ListSchedules()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	now := time.Now()
	out := make([]*lanpilotv1.TagSchedule, len(list))
	for i, sc := range list {
		out[i] = scheduleToProto(sc, now)
	}
	return connect.NewResponse(&lanpilotv1.ListSchedulesResponse{Schedules: out}), nil
}

func (s *LanpilotService) UpsertSchedule(
	ctx context.Context,
	req *connect.Request[lanpilotv1.UpsertScheduleRequest],
) (*connect.Response[lanpilotv1.UpsertScheduleResponse], error) {
	if s.d.Store == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("store not configured"))
	}
	if req.Msg.Schedule == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("schedule is required"))
	}
	sc := req.Msg.Schedule
	days := make([]int, len(sc.DaysOfWeek))
	for i, d := range sc.DaysOfWeek {
		days[i] = int(d)
	}
	saved, err := s.d.Store.UpsertSchedule(store.TagSchedule{
		ID:          sc.Id,
		Name:        sc.Name,
		TargetType:  sc.TargetType,
		TargetValue: sc.TargetValue,
		Tag:         sc.Tag,
		Action:      sc.Action,
		DaysOfWeek:  days,
		StartTime:   sc.StartTime,
		EndTime:     sc.EndTime,
		Enabled:     sc.Enabled,
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	rs := s.applyPolicyChanges()
	s.recordAudit("upsert_schedule", saved.Name, fmt.Sprintf("%s %s -> %s tag %q (%s-%s)", saved.TargetType, saved.TargetValue, saved.Action, saved.Tag, saved.StartTime, saved.EndTime))
	return connect.NewResponse(&lanpilotv1.UpsertScheduleResponse{
		Schedule:     scheduleToProto(saved, time.Now()),
		ReloadStatus: rs,
	}), nil
}

func (s *LanpilotService) DeleteSchedule(
	ctx context.Context,
	req *connect.Request[lanpilotv1.DeleteScheduleRequest],
) (*connect.Response[lanpilotv1.DeleteScheduleResponse], error) {
	if s.d.Store == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("store not configured"))
	}
	if err := s.d.Store.DeleteSchedule(req.Msg.Id); err != nil {
		code := connect.CodeInternal
		if strings.Contains(err.Error(), "not found") {
			code = connect.CodeNotFound
		}
		return nil, connect.NewError(code, err)
	}
	rs := s.applyPolicyChanges()
	s.recordAudit("delete_schedule", fmt.Sprintf("schedule:%d", req.Msg.Id), "deleted schedule")
	return connect.NewResponse(&lanpilotv1.DeleteScheduleResponse{Success: true, ReloadStatus: rs}), nil
}

func (s *LanpilotService) ListAuditLog(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListAuditLogRequest],
) (*connect.Response[lanpilotv1.ListAuditLogResponse], error) {
	if s.d.Store == nil {
		return connect.NewResponse(&lanpilotv1.ListAuditLogResponse{}), nil
	}
	entries, err := s.d.Store.ListAuditLog(int(req.Msg.Limit))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := make([]*lanpilotv1.AuditEntry, len(entries))
	for i, e := range entries {
		out[i] = &lanpilotv1.AuditEntry{
			Id:            e.ID,
			TimestampUnix: e.Timestamp.Unix(),
			Actor:         e.Actor,
			Action:        e.Action,
			Target:        e.Target,
			Details:       e.Details,
		}
	}
	return connect.NewResponse(&lanpilotv1.ListAuditLogResponse{Entries: out}), nil
}
