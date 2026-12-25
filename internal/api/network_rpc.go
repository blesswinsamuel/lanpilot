package api

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	lanpilotv1 "github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1"
	"github.com/blesswinsamuel/lanpilot/internal/lanpilot"
	"github.com/blesswinsamuel/lanpilot/internal/lanpilot/oui"
	"github.com/blesswinsamuel/lanpilot/internal/networkmgr"
)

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

func (s *LanpilotService) ListConnections(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListConnectionsRequest],
) (*connect.Response[lanpilotv1.ListConnectionsResponse], error) {
	limit := int(req.Msg.Limit)
	if limit > 1000 {
		limit = 1000
	}
	raw, err := lanpilot.ReadConntrack("", req.Msg.IpFilter, req.Msg.Protocol, limit)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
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

func (s *LanpilotService) ListConfigDnsRecords(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListConfigDnsRecordsRequest],
) (*connect.Response[lanpilotv1.ListConfigDnsRecordsResponse], error) {
	if s.networkMgr == nil {
		return connect.NewResponse(&lanpilotv1.ListConfigDnsRecordsResponse{}), nil
	}
	recs := s.networkMgr.GetDnsRecords()
	res := make([]*lanpilotv1.ConfigDnsRecord, len(recs))
	for i, r := range recs {
		res[i] = &lanpilotv1.ConfigDnsRecord{
			Name:    r.Name,
			Ip:      r.IP,
			Aliases: r.Aliases,
		}
	}
	return connect.NewResponse(&lanpilotv1.ListConfigDnsRecordsResponse{Records: res}), nil
}

func (s *LanpilotService) UpsertConfigDnsRecord(
	ctx context.Context,
	req *connect.Request[lanpilotv1.UpsertConfigDnsRecordRequest],
) (*connect.Response[lanpilotv1.UpsertConfigDnsRecordResponse], error) {
	if s.networkMgr == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("network manager not configured"))
	}
	r := req.Msg.Record
	if r == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("record is required"))
	}
	rec := networkmgr.DnsRecord{
		Name:    r.Name,
		IP:      r.Ip,
		Aliases: r.Aliases,
	}
	if err := s.networkMgr.UpsertDnsRecordByName(req.Msg.OriginalName, rec); err != nil {
		code := connect.CodeInvalidArgument
		if strings.Contains(err.Error(), "dnsmasq") || strings.Contains(err.Error(), "nftables") {
			code = connect.CodeInternal
		}
		return nil, connect.NewError(code, err)
	}
	s.recordAudit("upsert_dns", rec.Name, rec.IP)
	return connect.NewResponse(&lanpilotv1.UpsertConfigDnsRecordResponse{
		Record: &lanpilotv1.ConfigDnsRecord{
			Name:    rec.Name,
			Ip:      rec.IP,
			Aliases: rec.Aliases,
		},
		ReloadStatus: reloadStatusToProto(s.networkMgr.GetReloadStatus()),
	}), nil
}

func (s *LanpilotService) DeleteConfigDnsRecord(
	ctx context.Context,
	req *connect.Request[lanpilotv1.DeleteConfigDnsRecordRequest],
) (*connect.Response[lanpilotv1.DeleteConfigDnsRecordResponse], error) {
	if s.networkMgr == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("network manager not configured"))
	}
	if err := s.networkMgr.DeleteDnsRecord(req.Msg.Name); err != nil {
		code := connect.CodeInternal
		if strings.Contains(err.Error(), "not found") {
			code = connect.CodeNotFound
		}
		return nil, connect.NewError(code, err)
	}
	s.recordAudit("delete_dns", req.Msg.Name, "deleted DNS record")
	return connect.NewResponse(&lanpilotv1.DeleteConfigDnsRecordResponse{
		Success:      true,
		ReloadStatus: reloadStatusToProto(s.networkMgr.GetReloadStatus()),
	}), nil
}
