package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"time"

	"connectrpc.com/connect"
	lanpilotv1 "github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1"
	"github.com/blesswinsamuel/lanpilot/internal/networkmgr"
	"github.com/blesswinsamuel/lanpilot/internal/tsdb"
)

func overrideToProto(ov tsdb.DeviceOverride) *lanpilotv1.DeviceOverride {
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

func scheduleToProto(s tsdb.TagSchedule, now time.Time) *lanpilotv1.TagSchedule {
	days := make([]int32, len(s.DaysOfWeek))
	for i, d := range s.DaysOfWeek {
		days[i] = int32(d)
	}
	return &lanpilotv1.TagSchedule{
		Id:            s.ID,
		Name:          s.Name,
		TargetType:    s.TargetType,
		TargetValue:   s.TargetValue,
		Tag:           s.Tag,
		Action:        s.Action,
		DaysOfWeek:    days,
		StartTime:     s.StartTime,
		EndTime:       s.EndTime,
		Enabled:       s.Enabled,
		ActiveNow:     s.IsActiveAt(now),
		CreatedAtUnix: s.CreatedAt.Unix(),
	}
}

func (s *LanpilotService) applyPolicyChanges() *lanpilotv1.ReloadStatus {
	if s.networkMgr == nil {
		return nil
	}
	if err := s.networkMgr.ApplyRuntimeChanges(); err != nil {
		log.Printf("warn: failed applying runtime policy changes: %v", err)
	}
	return reloadStatusToProto(s.networkMgr.GetReloadStatus())
}

// ComputeRuntimeTagOverridesForDevices combines active SQLite overrides and currently active
// schedules against the supplied device snapshot without calling back into networkMgr.
func (s *LanpilotService) ComputeRuntimeTagOverridesForDevices(now time.Time, configDevs []networkmgr.Device) []networkmgr.TagOverride {
	if s.tsdbDB == nil {
		return nil
	}
	schedules, _ := s.tsdbDB.ListSchedules()
	overrides, _ := s.tsdbDB.ListActiveOverrides(now)
	return ComputeRuntimeTagOverridesWith(now, configDevs, schedules, overrides)
}

// ComputeRuntimeTagOverridesWith combines pre-fetched schedules and active overrides
// against the supplied device snapshot.
func ComputeRuntimeTagOverridesWith(
	now time.Time,
	configDevs []networkmgr.Device,
	schedules []tsdb.TagSchedule,
	overrides []tsdb.DeviceOverride,
) []networkmgr.TagOverride {
	var out []networkmgr.TagOverride

	for _, sched := range schedules {
		if !sched.IsActiveAt(now) {
			continue
		}
		if sched.TargetType == "device" {
			tv := strings.ToLower(strings.TrimSpace(sched.TargetValue))
			matched := false
			for _, d := range configDevs {
				if strings.ToLower(d.ID) == tv || strings.ToLower(d.MAC) == tv || d.IP == tv {
					out = append(out, networkmgr.TagOverride{MAC: d.MAC, IP: d.IP, Tag: sched.Tag, Action: sched.Action})
					matched = true
				}
			}
			if !matched {
				if _, err := net.ParseMAC(tv); err == nil {
					out = append(out, networkmgr.TagOverride{MAC: tv, Tag: sched.Tag, Action: sched.Action})
				} else {
					out = append(out, networkmgr.TagOverride{IP: tv, Tag: sched.Tag, Action: sched.Action})
				}
			}
		} else if sched.TargetType == "tag" {
			wantTag := strings.ToLower(strings.TrimSpace(sched.TargetValue))
			for _, d := range configDevs {
				for _, t := range d.Tags {
					if strings.ToLower(t) == wantTag {
						out = append(out, networkmgr.TagOverride{MAC: d.MAC, IP: d.IP, Tag: sched.Tag, Action: sched.Action})
						break
					}
				}
			}
		}
	}

	for _, ov := range overrides {
		out = append(out, networkmgr.TagOverride{MAC: ov.MAC, IP: ov.IP, Tag: ov.Tag, Action: ov.Action})
	}

	return out
}

type runtimePolicyIndex struct {
	tagsByMAC map[string][]networkmgr.TagOverride
	tagsByIP  map[string][]networkmgr.TagOverride
	ovsByMAC  map[string][]*lanpilotv1.DeviceOverride
	ovsByIP   map[string][]*lanpilotv1.DeviceOverride
}

func newRuntimePolicyIndex(allOverrides []tsdb.DeviceOverride, runtimeTags []networkmgr.TagOverride) runtimePolicyIndex {
	idx := runtimePolicyIndex{
		tagsByMAC: make(map[string][]networkmgr.TagOverride),
		tagsByIP:  make(map[string][]networkmgr.TagOverride),
		ovsByMAC:  make(map[string][]*lanpilotv1.DeviceOverride),
		ovsByIP:   make(map[string][]*lanpilotv1.DeviceOverride),
	}
	for _, rt := range runtimeTags {
		if m := strings.ToLower(strings.TrimSpace(rt.MAC)); m != "" {
			idx.tagsByMAC[m] = append(idx.tagsByMAC[m], rt)
		}
		if ip := strings.TrimSpace(rt.IP); ip != "" {
			idx.tagsByIP[ip] = append(idx.tagsByIP[ip], rt)
		}
	}
	for _, ov := range allOverrides {
		p := overrideToProto(ov)
		if m := strings.ToLower(strings.TrimSpace(ov.MAC)); m != "" {
			idx.ovsByMAC[m] = append(idx.ovsByMAC[m], p)
		}
		if ip := strings.TrimSpace(ov.IP); ip != "" {
			idx.ovsByIP[ip] = append(idx.ovsByIP[ip], p)
		}
	}
	return idx
}

func (idx runtimePolicyIndex) resolve(baseTags []string, mac, ip string) (effective []string, isPaused bool, matchedOverrides []*lanpilotv1.DeviceOverride) {
	lMAC := strings.ToLower(strings.TrimSpace(mac))
	lIP := strings.TrimSpace(ip)

	var relevantTags []networkmgr.TagOverride
	if lMAC != "" {
		relevantTags = append(relevantTags, idx.tagsByMAC[lMAC]...)
	}
	if lIP != "" {
		relevantTags = append(relevantTags, idx.tagsByIP[lIP]...)
	}
	effective = networkmgr.ComputeEffectiveTags(baseTags, lMAC, lIP, relevantTags)
	for _, t := range effective {
		if t == "paused" {
			isPaused = true
			break
		}
	}

	var macOvs, ipOvs []*lanpilotv1.DeviceOverride
	if lMAC != "" {
		macOvs = idx.ovsByMAC[lMAC]
	}
	if lIP != "" {
		ipOvs = idx.ovsByIP[lIP]
	}
	if len(macOvs) == 0 {
		matchedOverrides = ipOvs
	} else if len(ipOvs) == 0 {
		matchedOverrides = macOvs
	} else {
		seen := make(map[int64]bool, len(macOvs)+len(ipOvs))
		matchedOverrides = make([]*lanpilotv1.DeviceOverride, 0, len(macOvs)+len(ipOvs))
		for _, ov := range macOvs {
			if !seen[ov.Id] {
				seen[ov.Id] = true
				matchedOverrides = append(matchedOverrides, ov)
			}
		}
		for _, ov := range ipOvs {
			if !seen[ov.Id] {
				seen[ov.Id] = true
				matchedOverrides = append(matchedOverrides, ov)
			}
		}
	}
	return effective, isPaused, matchedOverrides
}

func (s *LanpilotService) ListNftablesSets(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListNftablesSetsRequest],
) (*connect.Response[lanpilotv1.ListNftablesSetsResponse], error) {
	if s.networkMgr == nil {
		return connect.NewResponse(&lanpilotv1.ListNftablesSetsResponse{}), nil
	}
	statuses := s.networkMgr.GetNftablesSetStatuses()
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
		ReloadStatus: reloadStatusToProto(s.networkMgr.GetReloadStatus()),
	}), nil
}

func (s *LanpilotService) ListOverrides(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListOverridesRequest],
) (*connect.Response[lanpilotv1.ListOverridesResponse], error) {
	if s.tsdbDB == nil {
		return connect.NewResponse(&lanpilotv1.ListOverridesResponse{}), nil
	}
	ovs, err := s.tsdbDB.ListActiveOverrides(time.Now())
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
	if s.tsdbDB == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("database not configured"))
	}
	var expiresAt time.Time
	if req.Msg.DurationSeconds > 0 {
		expiresAt = time.Now().Add(time.Duration(req.Msg.DurationSeconds) * time.Second)
	}
	ov, err := s.tsdbDB.CreateOverride(tsdb.DeviceOverride{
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
	if s.tsdbDB == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("database not configured"))
	}
	if err := s.tsdbDB.DeleteOverride(req.Msg.Id); err != nil {
		code := connect.CodeInternal
		if strings.Contains(err.Error(), "not found") {
			code = connect.CodeNotFound
		}
		return nil, connect.NewError(code, err)
	}
	rs := s.applyPolicyChanges()
	s.recordAudit("delete_override", fmt.Sprintf("override:%d", req.Msg.Id), "removed override")
	return connect.NewResponse(&lanpilotv1.DeleteOverrideResponse{
		Success:      true,
		ReloadStatus: rs,
	}), nil
}

func (s *LanpilotService) ListSchedules(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListSchedulesRequest],
) (*connect.Response[lanpilotv1.ListSchedulesResponse], error) {
	if s.tsdbDB == nil {
		return connect.NewResponse(&lanpilotv1.ListSchedulesResponse{}), nil
	}
	list, err := s.tsdbDB.ListSchedules()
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
	if s.tsdbDB == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("database not configured"))
	}
	if req.Msg.Schedule == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("schedule is required"))
	}
	sc := req.Msg.Schedule
	days := make([]int, len(sc.DaysOfWeek))
	for i, d := range sc.DaysOfWeek {
		days[i] = int(d)
	}
	saved, err := s.tsdbDB.UpsertSchedule(tsdb.TagSchedule{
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
	if s.tsdbDB == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("database not configured"))
	}
	if err := s.tsdbDB.DeleteSchedule(req.Msg.Id); err != nil {
		code := connect.CodeInternal
		if strings.Contains(err.Error(), "not found") {
			code = connect.CodeNotFound
		}
		return nil, connect.NewError(code, err)
	}
	rs := s.applyPolicyChanges()
	s.recordAudit("delete_schedule", fmt.Sprintf("schedule:%d", req.Msg.Id), "deleted schedule")
	return connect.NewResponse(&lanpilotv1.DeleteScheduleResponse{
		Success:      true,
		ReloadStatus: rs,
	}), nil
}

func (s *LanpilotService) ListAuditLog(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListAuditLogRequest],
) (*connect.Response[lanpilotv1.ListAuditLogResponse], error) {
	if s.tsdbDB == nil {
		return connect.NewResponse(&lanpilotv1.ListAuditLogResponse{}), nil
	}
	limit := int(req.Msg.Limit)
	if limit > 500 {
		limit = 500
	}
	entries, err := s.tsdbDB.ListAuditLog(limit)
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
