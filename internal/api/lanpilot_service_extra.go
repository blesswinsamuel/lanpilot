package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	lanpilotv1 "github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1"
	"github.com/blesswinsamuel/lanpilot/internal/lanpilot"
	"github.com/blesswinsamuel/lanpilot/internal/networkmgr"
	"github.com/blesswinsamuel/lanpilot/internal/tsdb"
	"github.com/endobit/oui"
)

func reloadStatusToProto(rs networkmgr.ReloadStatus) *lanpilotv1.ReloadStatus {
	var lastUnix int64
	if !rs.LastReloadTime.IsZero() {
		lastUnix = rs.LastReloadTime.Unix()
	}
	return &lanpilotv1.ReloadStatus{
		DnsmasqOk:      rs.DnsmasqOK,
		DnsmasqError:   rs.DnsmasqError,
		NftablesOk:     rs.NftablesOK,
		NftablesError:  rs.NftablesError,
		LastReloadUnix: lastUnix,
		ConfigError:    rs.ConfigError,
	}
}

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

func (s *LanpilotService) recordAudit(action, target, details string) {
	if s.tsdbDB == nil {
		return
	}
	actor := "open"
	if s.authManager != nil && s.authManager.Enabled() {
		actor = "admin"
	}
	if err := s.tsdbDB.RecordAudit(actor, action, target, details); err != nil {
		log.Printf("warn: failed to write audit log: %v", err)
	}
}

// ComputeRuntimeTagOverrides combines active SQLite overrides and currently active schedules.
func (s *LanpilotService) ComputeRuntimeTagOverrides(now time.Time) []networkmgr.TagOverride {
	var configDevs []networkmgr.Device
	if s.networkMgr != nil {
		configDevs = s.networkMgr.GetDevices()
	}
	return s.ComputeRuntimeTagOverridesForDevices(now, configDevs)
}

// ComputeRuntimeTagOverridesForDevices combines active SQLite overrides and currently active
// schedules against the supplied device snapshot without calling back into networkMgr.
func (s *LanpilotService) ComputeRuntimeTagOverridesForDevices(now time.Time, configDevs []networkmgr.Device) []networkmgr.TagOverride {
	if s.tsdbDB == nil {
		return nil
	}
	var out []networkmgr.TagOverride

	// 1. Active schedules (lower priority than explicit manual overrides)
	if schedules, err := s.tsdbDB.ListSchedules(); err == nil {
		for _, sched := range schedules {
			if !sched.IsActiveAt(now) {
				continue
			}
			if sched.TargetType == "device" {
				tv := strings.ToLower(strings.TrimSpace(sched.TargetValue))
				matched := false
				for _, d := range configDevs {
					if strings.ToLower(d.ID) == tv || strings.ToLower(d.MAC) == tv || d.IP == tv {
						out = append(out, networkmgr.TagOverride{
							MAC:    d.MAC,
							IP:     d.IP,
							Tag:    sched.Tag,
							Action: sched.Action,
						})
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
							out = append(out, networkmgr.TagOverride{
								MAC:    d.MAC,
								IP:     d.IP,
								Tag:    sched.Tag,
								Action: sched.Action,
							})
							break
						}
					}
				}
			}
		}
	}

	// 2. Manual temporary/indefinite overrides (higher priority)
	if overrides, err := s.tsdbDB.ListActiveOverrides(now); err == nil {
		for _, ov := range overrides {
			out = append(out, networkmgr.TagOverride{
				MAC:    ov.MAC,
				IP:     ov.IP,
				Tag:    ov.Tag,
				Action: ov.Action,
			})
		}
	}

	return out
}

// StartPolicyLoop periodically expires overrides and re-evaluates recurring schedules.
func (s *LanpilotService) StartPolicyLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if s.tsdbDB != nil {
				if purged, err := s.tsdbDB.PurgeExpiredOverrides(now); err == nil && purged > 0 {
					log.Printf("info: expired %d runtime override(s)", purged)
				}
			}
			if s.networkMgr != nil {
				if err := s.networkMgr.ApplyRuntimeChanges(); err != nil {
					log.Printf("warn: policy loop reload failed: %v", err)
				}
			}
		}
	}
}

// Auth RPCs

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

// System Health & Reload

func (s *LanpilotService) GetSystemHealth(
	ctx context.Context,
	req *connect.Request[lanpilotv1.GetSystemHealthRequest],
) (*connect.Response[lanpilotv1.GetSystemHealthResponse], error) {
	diskPath := "/"
	if s.dbPath != "" && s.dbPath != ":memory:" {
		diskPath = filepath.Dir(s.dbPath)
	}
	sh := lanpilot.ReadSystemHealth(diskPath)

	ifaces := make([]*lanpilotv1.InterfaceStatus, len(sh.Interfaces))
	for i, ifc := range sh.Interfaces {
		ifaces[i] = &lanpilotv1.InterfaceStatus{
			Name:      ifc.Name,
			OperState: ifc.OperState,
			SpeedMbps: ifc.SpeedMbps,
			Mac:       ifc.MAC,
		}
	}

	var reloadProto *lanpilotv1.ReloadStatus
	if s.networkMgr != nil {
		reloadProto = reloadStatusToProto(s.networkMgr.GetReloadStatus())
	} else {
		reloadProto = &lanpilotv1.ReloadStatus{
			DnsmasqOk:    false,
			DnsmasqError: "network manager unavailable",
			NftablesOk:   false,
			NftablesError: "network manager unavailable",
		}
	}

	// Count unknown online/recent devices and active overrides
	var unknownCount int32
	if s.arpCollector != nil && s.networkMgr != nil {
		cfgDevs := s.networkMgr.GetDevices()
		cfgMACs := make(map[string]bool, len(cfgDevs))
		cfgIPs := make(map[string]bool, len(cfgDevs))
		for _, cd := range cfgDevs {
			if cd.MAC != "" {
				cfgMACs[strings.ToLower(cd.MAC)] = true
			}
			if cd.IP != "" {
				cfgIPs[cd.IP] = true
			}
		}
		seen := make(map[string]bool)
		for _, d := range s.arpCollector.GetDevices() {
			if !d.IsValid {
				continue
			}
			mac := strings.ToLower(d.HWAddr)
			if seen[mac] {
				continue
			}
			seen[mac] = true
			if !cfgMACs[mac] && !cfgIPs[d.IPAddr] {
				unknownCount++
			}
		}
	}

	var activeOverrides int32
	if s.tsdbDB != nil {
		if ovs, err := s.tsdbDB.ListActiveOverrides(time.Now()); err == nil {
			activeOverrides = int32(len(ovs))
		}
	}

	return connect.NewResponse(&lanpilotv1.GetSystemHealthResponse{
		Load_1:               sh.Load1,
		Load_5:               sh.Load5,
		Load_15:              sh.Load15,
		UptimeSeconds:        sh.UptimeSeconds,
		MemTotalBytes:        sh.MemTotalBytes,
		MemAvailBytes:        sh.MemAvailBytes,
		DiskTotalBytes:       sh.DiskTotalBytes,
		DiskAvailBytes:       sh.DiskAvailBytes,
		TempCelsius:          sh.TempCelsius,
		Interfaces:           ifaces,
		ReloadStatus:         reloadProto,
		UnknownDevicesCount:  unknownCount,
		ActiveOverridesCount: activeOverrides,
	}), nil
}

func (s *LanpilotService) ReloadConfig(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ReloadConfigRequest],
) (*connect.Response[lanpilotv1.ReloadConfigResponse], error) {
	if s.networkMgr == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("network manager not configured"))
	}
	rs, err := s.networkMgr.ReloadNow()
	s.recordAudit("reload_config", "system", func() string {
		if err != nil {
			return "error: " + err.Error()
		}
		return "ok"
	}())
	resp := &lanpilotv1.ReloadConfigResponse{
		Success:      err == nil,
		ReloadStatus: reloadStatusToProto(rs),
	}
	if err != nil {
		resp.ErrorMessage = err.Error()
	}
	return connect.NewResponse(resp), nil
}

// DHCP Leases

func (s *LanpilotService) ListDhcpLeases(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListDhcpLeasesRequest],
) (*connect.Response[lanpilotv1.ListDhcpLeasesResponse], error) {
	if s.dhcpReader == nil {
		return connect.NewResponse(&lanpilotv1.ListDhcpLeasesResponse{}), nil
	}
	leases, err := s.dhcpReader.GetLeases()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var cfgDevs []networkmgr.Device
	if s.networkMgr != nil {
		cfgDevs = s.networkMgr.GetDevices()
	}
	cfgByIP := make(map[string]networkmgr.Device, len(cfgDevs))
	cfgByMAC := make(map[string]networkmgr.Device, len(cfgDevs))
	for _, cd := range cfgDevs {
		if cd.IP != "" {
			cfgByIP[cd.IP] = cd
		}
		if cd.MAC != "" {
			cfgByMAC[strings.ToLower(cd.MAC)] = cd
		}
	}

	out := make([]*lanpilotv1.DhcpLeaseEntry, 0, len(leases))
	for _, l := range leases {
		var matched *networkmgr.Device
		if cd, ok := cfgByIP[l.IPAddr]; ok {
			matched = &cd
		} else if cd, ok := cfgByMAC[strings.ToLower(l.MACAddr)]; ok {
			matched = &cd
		}
		entry := &lanpilotv1.DhcpLeaseEntry{
			IpAddr:     l.IPAddr,
			MacAddr:    l.MACAddr,
			Hostname:   l.Hostname,
			ClientId:   l.ClientID,
			ExpireUnix: l.Expire.Unix(),
			Vendor:     oui.Vendor(l.MACAddr),
		}
		if matched != nil {
			entry.IsConfigured = true
			entry.ConfigId = matched.ID
			entry.ConfigName = matched.Name
			entry.Vlan = matched.Vlan
		}
		out = append(out, entry)
	}
	return connect.NewResponse(&lanpilotv1.ListDhcpLeasesResponse{Leases: out}), nil
}

// Conntrack

func (s *LanpilotService) ListConnections(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListConnectionsRequest],
) (*connect.Response[lanpilotv1.ListConnectionsResponse], error) {
	raw, err := lanpilot.ReadConntrack("", req.Msg.IpFilter, req.Msg.Protocol, int(req.Msg.Limit))
	if err != nil {
		return connect.NewResponse(&lanpilotv1.ListConnectionsResponse{
			ErrorMessage: err.Error(),
		}), nil
	}

	ipToName := make(map[string]string)
	if s.networkMgr != nil {
		for _, cd := range s.networkMgr.GetDevices() {
			if cd.IP != "" && cd.Name != "" {
				ipToName[cd.IP] = cd.Name
			}
		}
	}

	out := make([]*lanpilotv1.ConnectionEntry, len(raw))
	for i, c := range raw {
		out[i] = &lanpilotv1.ConnectionEntry{
			Protocol:    c.Protocol,
			State:       c.State,
			SrcIp:       c.SrcIP,
			SrcPort:     int32(c.SrcPort),
			DstIp:       c.DstIP,
			DstPort:     int32(c.DstPort),
			SrcHostname: ipToName[c.SrcIP],
			DstHostname: ipToName[c.DstIP],
			BytesSent:   c.BytesSent,
			BytesRecv:   c.BytesRecv,
			PacketsSent: c.PacketsSent,
			PacketsRecv: c.PacketsRecv,
			TimeoutSec:  int32(c.TimeoutSec),
		}
	}
	return connect.NewResponse(&lanpilotv1.ListConnectionsResponse{Connections: out}), nil
}

// Tailscale

func (s *LanpilotService) GetTailscaleStatus(
	ctx context.Context,
	req *connect.Request[lanpilotv1.GetTailscaleStatusRequest],
) (*connect.Response[lanpilotv1.GetTailscaleStatusResponse], error) {
	st := lanpilot.GetTailscaleStatus(ctx)
	convert := func(p *lanpilot.TailscalePeer) *lanpilotv1.TailscalePeer {
		if p == nil {
			return nil
		}
		return &lanpilotv1.TailscalePeer{
			HostName:       p.HostName,
			DnsName:        p.DNSName,
			TailscaleIps:   p.TailscaleIPs,
			Os:             p.OS,
			Online:         p.Online,
			Active:         p.Active,
			ExitNode:       p.ExitNode,
			ExitNodeOption: p.ExitNodeOption,
			Relay:          p.Relay,
			CurAddr:        p.CurAddr,
			RxBytes:        p.RxBytes,
			TxBytes:        p.TxBytes,
			LastSeenUnix:   p.LastSeenUnix,
		}
	}
	peers := make([]*lanpilotv1.TailscalePeer, len(st.Peers))
	for i := range st.Peers {
		peers[i] = convert(&st.Peers[i])
	}
	return connect.NewResponse(&lanpilotv1.GetTailscaleStatusResponse{
		Available:    st.Available,
		BackendState: st.BackendState,
		ErrorMessage: st.ErrorMessage,
		Self:         convert(st.Self),
		Peers:        peers,
	}), nil
}

// nftables Sets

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

// Overrides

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

	var rs *lanpilotv1.ReloadStatus
	if s.networkMgr != nil {
		_ = s.networkMgr.ApplyRuntimeChanges()
		rs = reloadStatusToProto(s.networkMgr.GetReloadStatus())
	}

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
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	var rs *lanpilotv1.ReloadStatus
	if s.networkMgr != nil {
		_ = s.networkMgr.ApplyRuntimeChanges()
		rs = reloadStatusToProto(s.networkMgr.GetReloadStatus())
	}
	s.recordAudit("delete_override", fmt.Sprintf("override:%d", req.Msg.Id), "removed override")
	return connect.NewResponse(&lanpilotv1.DeleteOverrideResponse{
		Success:      true,
		ReloadStatus: rs,
	}), nil
}

// Schedules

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

	var rs *lanpilotv1.ReloadStatus
	if s.networkMgr != nil {
		_ = s.networkMgr.ApplyRuntimeChanges()
		rs = reloadStatusToProto(s.networkMgr.GetReloadStatus())
	}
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
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	var rs *lanpilotv1.ReloadStatus
	if s.networkMgr != nil {
		_ = s.networkMgr.ApplyRuntimeChanges()
		rs = reloadStatusToProto(s.networkMgr.GetReloadStatus())
	}
	s.recordAudit("delete_schedule", fmt.Sprintf("schedule:%d", req.Msg.Id), "deleted schedule")
	return connect.NewResponse(&lanpilotv1.DeleteScheduleResponse{
		Success:      true,
		ReloadStatus: rs,
	}), nil
}

// Audit Log

func (s *LanpilotService) ListAuditLog(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListAuditLogRequest],
) (*connect.Response[lanpilotv1.ListAuditLogResponse], error) {
	if s.tsdbDB == nil {
		return connect.NewResponse(&lanpilotv1.ListAuditLogResponse{}), nil
	}
	entries, err := s.tsdbDB.ListAuditLog(int(req.Msg.Limit))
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

func computeDeviceEffectiveTagsAndOverrides(
	baseTags []string,
	mac, ip string,
	allOverrides []tsdb.DeviceOverride,
	runtimeTags []networkmgr.TagOverride,
) (effective []string, isPaused bool, matchedOverrides []*lanpilotv1.DeviceOverride) {
	tagSet := make(map[string]bool, len(baseTags))
	for _, t := range baseTags {
		tt := strings.ToLower(strings.TrimSpace(t))
		if tt != "" {
			tagSet[tt] = true
		}
	}
	lMAC := strings.ToLower(strings.TrimSpace(mac))
	lIP := strings.TrimSpace(ip)
	for _, ov := range runtimeTags {
		if (ov.MAC != "" && lMAC != "" && strings.ToLower(ov.MAC) == lMAC) ||
			(ov.IP != "" && lIP != "" && ov.IP == lIP) {
			t := strings.ToLower(strings.TrimSpace(ov.Tag))
			if ov.Action == "remove" {
				delete(tagSet, t)
			} else if t != "" {
				tagSet[t] = true
			}
		}
	}
	for _, ov := range allOverrides {
		if (ov.MAC != "" && lMAC != "" && strings.ToLower(ov.MAC) == lMAC) ||
			(ov.IP != "" && lIP != "" && ov.IP == lIP) {
			matchedOverrides = append(matchedOverrides, overrideToProto(ov))
		}
	}
	for t := range tagSet {
		effective = append(effective, t)
	}
	slices.Sort(effective)
	isPaused = tagSet["paused"]
	return effective, isPaused, matchedOverrides
}
