package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"connectrpc.com/connect"
	lanpilotv1 "github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1"
	"github.com/blesswinsamuel/lanpilot/internal/device"
	"github.com/blesswinsamuel/lanpilot/internal/policy"
	"github.com/blesswinsamuel/lanpilot/internal/probe"
)

func deviceViewToProto(v device.View, includeDetails bool) *lanpilotv1.Device {
	var arp *lanpilotv1.ArpInfo
	if v.HasArpInfo {
		arp = &lanpilotv1.ArpInfo{Flags: v.ArpFlags, IsValid: v.ArpValid, Interface: v.ArpIface}
	}
	var lease *lanpilotv1.DhcpLeaseInfo
	if v.HasLease {
		lease = &lanpilotv1.DhcpLeaseInfo{
			Hostname:   v.LeaseHostname,
			ClientId:   v.LeaseClientID,
			ExpireUnix: v.LeaseExpire,
		}
	}
	var ovs []*lanpilotv1.DeviceOverride
	if len(v.ActiveOverrides) > 0 {
		ovs = make([]*lanpilotv1.DeviceOverride, len(v.ActiveOverrides))
		for i, ov := range v.ActiveOverrides {
			ovs[i] = overrideToProto(ov)
		}
	}
	var protos []*lanpilotv1.ProtocolTraffic
	var peers []*lanpilotv1.PeerTraffic
	if includeDetails {
		protos = make([]*lanpilotv1.ProtocolTraffic, len(v.Protocols))
		for i, p := range v.Protocols {
			protos[i] = &lanpilotv1.ProtocolTraffic{
				Protocol: p.Protocol,
				Traffic: &lanpilotv1.DirectionalTraffic{
					DownloadBytes:         p.RxBytes,
					UploadBytes:           p.TxBytes,
					DownloadPackets:       p.RxPackets,
					UploadPackets:         p.TxPackets,
					DownloadBytesPerSec:   p.RxBps,
					UploadBytesPerSec:     p.TxBps,
					DownloadPacketsPerSec: p.RxPps,
					UploadPacketsPerSec:   p.TxPps,
				},
			}
		}
		peers = make([]*lanpilotv1.PeerTraffic, len(v.Peers))
		for i, p := range v.Peers {
			peers[i] = &lanpilotv1.PeerTraffic{
				IpAddr:   p.IPAddr,
				Hostname: p.Hostname,
				Traffic: &lanpilotv1.DirectionalTraffic{
					DownloadBytes:         p.RxBytes,
					UploadBytes:           p.TxBytes,
					DownloadPackets:       p.RxPackets,
					UploadPackets:         p.TxPackets,
					DownloadBytesPerSec:   p.RxBps,
					UploadBytesPerSec:     p.TxBps,
					DownloadPacketsPerSec: p.RxPps,
					UploadPacketsPerSec:   p.TxPps,
				},
			}
		}
	}
	return &lanpilotv1.Device{
		IpAddr:        v.IPAddr,
		MacAddr:       v.MACAddr,
		Hostname:      v.Hostname,
		Interface:     v.Interface,
		Status:        v.Status,
		FirstSeenUnix: v.FirstSeenUnix,
		LastSeenUnix:  v.LastSeenUnix,
		Arp:           arp,
		Total: &lanpilotv1.DirectionalTraffic{
			DownloadBytes:         v.Usage.WanRxBytes + v.Usage.LanRxBytes,
			UploadBytes:           v.Usage.WanTxBytes + v.Usage.LanTxBytes,
			DownloadBytesPerSec:   v.Rate.DownloadBytesPerSec,
			UploadBytesPerSec:     v.Rate.UploadBytesPerSec,
			DownloadPacketsPerSec: v.Rate.DownloadPacketsPerSec,
			UploadPacketsPerSec:   v.Rate.UploadPacketsPerSec,
		},
		Wan: &lanpilotv1.DirectionalTraffic{
			DownloadBytes:         v.Usage.WanRxBytes,
			UploadBytes:           v.Usage.WanTxBytes,
			DownloadBytesPerSec:   v.Rate.WanDownloadBytesPerSec,
			UploadBytesPerSec:     v.Rate.WanUploadBytesPerSec,
			DownloadPacketsPerSec: v.Rate.WanDownloadPacketsPerSec,
			UploadPacketsPerSec:   v.Rate.WanUploadPacketsPerSec,
		},
		Lan: &lanpilotv1.DirectionalTraffic{
			DownloadBytes:         v.Usage.LanRxBytes,
			UploadBytes:           v.Usage.LanTxBytes,
			DownloadBytesPerSec:   v.Rate.LanDownloadBytesPerSec,
			UploadBytesPerSec:     v.Rate.LanUploadBytesPerSec,
			DownloadPacketsPerSec: v.Rate.LanDownloadPacketsPerSec,
			UploadPacketsPerSec:   v.Rate.LanUploadPacketsPerSec,
		},
		Protocols:       protos,
		Peers:           peers,
		Vendor:          v.Vendor,
		DhcpLease:       lease,
		Tags:            v.Tags,
		Vlan:            v.Vlan,
		ConfigName:      v.ConfigName,
		ConfigId:        v.ConfigID,
		ConfigHostnames: v.ConfigHostnames,
		IsConfigured:    v.IsConfigured,
		EffectiveTags:   v.EffectiveTags,
		IsPaused:        v.IsPaused,
		ActiveOverrides: ovs,
	}
}

func (s *LanpilotService) ListDevices(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListDevicesRequest],
) (*connect.Response[lanpilotv1.ListDevicesResponse], error) {
	if s.d.Devices == nil {
		return connect.NewResponse(&lanpilotv1.ListDevicesResponse{}), nil
	}
	to := req.Msg.ToUnix
	if to <= 0 {
		to = time.Now().Unix()
	}
	from := req.Msg.FromUnix
	if from <= 0 {
		from = to - 86400
	}
	views := s.d.Devices.List(from, to)
	out := make([]*lanpilotv1.Device, len(views))
	for i, v := range views {
		out[i] = deviceViewToProto(v, false)
	}
	return connect.NewResponse(&lanpilotv1.ListDevicesResponse{Devices: out}), nil
}

func (s *LanpilotService) GetDevice(
	ctx context.Context,
	req *connect.Request[lanpilotv1.GetDeviceRequest],
) (*connect.Response[lanpilotv1.GetDeviceResponse], error) {
	ip := strings.TrimSpace(req.Msg.IpAddr)
	if ip == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("ip_addr is required"))
	}
	if s.d.Devices == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("device service not configured"))
	}
	to := req.Msg.ToUnix
	if to <= 0 {
		to = time.Now().Unix()
	}
	from := req.Msg.FromUnix
	if from <= 0 {
		from = to - 86400
	}
	v, ok := s.d.Devices.Get(ip, from, to)
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("device %q not found", ip))
	}
	return connect.NewResponse(&lanpilotv1.GetDeviceResponse{Device: deviceViewToProto(v, true)}), nil
}

func (s *LanpilotService) ListConfigDevices(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListConfigDevicesRequest],
) (*connect.Response[lanpilotv1.ListConfigDevicesResponse], error) {
	if s.d.Policy == nil {
		return connect.NewResponse(&lanpilotv1.ListConfigDevicesResponse{}), nil
	}
	devs := s.d.Policy.GetDevices()
	out := make([]*lanpilotv1.ConfigDevice, len(devs))
	for i, d := range devs {
		out[i] = &lanpilotv1.ConfigDevice{
			Id:        d.ID,
			Name:      d.Name,
			Mac:       d.MAC,
			Vlan:      d.Vlan,
			Ip:        d.IP,
			Hostnames: d.Hostnames,
			Tags:      d.Tags,
		}
	}
	return connect.NewResponse(&lanpilotv1.ListConfigDevicesResponse{Devices: out}), nil
}

func (s *LanpilotService) UpsertConfigDevice(
	ctx context.Context,
	req *connect.Request[lanpilotv1.UpsertConfigDeviceRequest],
) (*connect.Response[lanpilotv1.UpsertConfigDeviceResponse], error) {
	if s.d.Policy == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("policy manager not configured"))
	}
	d := req.Msg.Device
	if d == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("device is required"))
	}
	dev := policy.Device{
		ID:        strings.TrimSpace(d.Id),
		Name:      d.Name,
		MAC:       d.Mac,
		Vlan:      d.Vlan,
		IP:        d.Ip,
		Hostnames: d.Hostnames,
		Tags:      d.Tags,
	}
	if dev.ID == "" {
		if slug := slugifyID(dev.Name); slug != "" {
			dev.ID = slug
		} else {
			dev.ID = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(dev.MAC)), ":", "-")
		}
	}
	if err := s.d.Policy.UpsertDeviceByID(req.Msg.OriginalId, dev); err != nil {
		code := connect.CodeInvalidArgument
		if strings.Contains(err.Error(), "dnsmasq") || strings.Contains(err.Error(), "nftables") {
			code = connect.CodeInternal
		}
		return nil, connect.NewError(code, err)
	}
	s.recordAudit("upsert_device", dev.ID, dev.IP+" ("+dev.MAC+")")
	return connect.NewResponse(&lanpilotv1.UpsertConfigDeviceResponse{
		Device: &lanpilotv1.ConfigDevice{
			Id:        dev.ID,
			Name:      dev.Name,
			Mac:       strings.ToLower(strings.TrimSpace(dev.MAC)),
			Vlan:      dev.Vlan,
			Ip:        dev.IP,
			Hostnames: dev.Hostnames,
			Tags:      dev.Tags,
		},
		ReloadStatus: reloadStatusToProto(s.d.Policy.GetReloadStatus()),
	}), nil
}

func (s *LanpilotService) DeleteConfigDevice(
	ctx context.Context,
	req *connect.Request[lanpilotv1.DeleteConfigDeviceRequest],
) (*connect.Response[lanpilotv1.DeleteConfigDeviceResponse], error) {
	if s.d.Policy == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("policy manager not configured"))
	}
	if err := s.d.Policy.DeleteDevice(req.Msg.Id); err != nil {
		code := connect.CodeInternal
		if strings.Contains(err.Error(), "not found") {
			code = connect.CodeNotFound
		}
		return nil, connect.NewError(code, err)
	}
	s.recordAudit("delete_device", req.Msg.Id, "deleted device reservation")
	return connect.NewResponse(&lanpilotv1.DeleteConfigDeviceResponse{
		Success:      true,
		ReloadStatus: reloadStatusToProto(s.d.Policy.GetReloadStatus()),
	}), nil
}

func (s *LanpilotService) PingDevice(
	ctx context.Context,
	req *connect.Request[lanpilotv1.PingDeviceRequest],
) (*connect.Response[lanpilotv1.PingDeviceResponse], error) {
	ip := strings.TrimSpace(req.Msg.IpAddr)
	if net.ParseIP(ip) == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid IP address %q", ip))
	}
	stats := probe.PingHost(ctx, ip, int(req.Msg.PacketCount), 2*time.Second)
	return connect.NewResponse(&lanpilotv1.PingDeviceResponse{
		IpAddr:            ip,
		IsReachable:       stats.IsReachable,
		PacketLossRatio:   stats.PacketLossRatio,
		MinLatencySeconds: stats.MinLatency.Seconds(),
		AvgLatencySeconds: stats.AvgLatency.Seconds(),
		MaxLatencySeconds: stats.MaxLatency.Seconds(),
		JitterSeconds:     stats.Jitter.Seconds(),
		RoundTripTimesMs:  stats.RoundTripTimesMS,
		ErrorMessage:      stats.LastError,
	}), nil
}

func (s *LanpilotService) LookupDns(
	ctx context.Context,
	req *connect.Request[lanpilotv1.LookupDnsRequest],
) (*connect.Response[lanpilotv1.LookupDnsResponse], error) {
	res := probe.LookupDNS(ctx, req.Msg.Domain, req.Msg.Server, 3*time.Second)
	return connect.NewResponse(&lanpilotv1.LookupDnsResponse{
		Ok:             res.OK,
		Domain:         res.Domain,
		Server:         res.Server,
		Addresses:      res.Addresses,
		LatencySeconds: res.Latency.Seconds(),
		ErrorMessage:   res.Error,
	}), nil
}

func (s *LanpilotService) CheckTcpPort(
	ctx context.Context,
	req *connect.Request[lanpilotv1.CheckTcpPortRequest],
) (*connect.Response[lanpilotv1.CheckTcpPortResponse], error) {
	res := probe.CheckTCPPort(ctx, req.Msg.Host, int(req.Msg.Port), 3*time.Second)
	return connect.NewResponse(&lanpilotv1.CheckTcpPortResponse{
		Open:           res.Open,
		Host:           res.Host,
		Port:           int32(res.Port),
		LatencySeconds: res.Latency.Seconds(),
		ErrorMessage:   res.Error,
	}), nil
}

func (s *LanpilotService) WakeOnLan(
	ctx context.Context,
	req *connect.Request[lanpilotv1.WakeOnLanRequest],
) (*connect.Response[lanpilotv1.WakeOnLanResponse], error) {
	mac := strings.TrimSpace(req.Msg.MacAddr)
	ip := strings.TrimSpace(req.Msg.IpAddr)
	iface := strings.TrimSpace(req.Msg.Interface)

	if mac == "" && ip != "" && s.d.Devices != nil {
		foundMAC, foundIface := s.d.Devices.LookupMAC(ip)
		mac = foundMAC
		if iface == "" {
			iface = foundIface
		}
	}
	if iface == "" && mac != "" && s.d.Devices != nil {
		iface = s.d.Devices.LookupInterfaceForMAC(mac)
	}
	if iface == "" {
		iface = s.d.InterfaceName
	}
	if mac == "" {
		return connect.NewResponse(&lanpilotv1.WakeOnLanResponse{
			Success:      false,
			ErrorMessage: "A valid MAC address is required for Wake-on-LAN",
		}), nil
	}
	res, err := probe.SendWakeOnLan(mac, ip, iface, s.d.LANSubnetCIDR)
	if err != nil {
		return connect.NewResponse(&lanpilotv1.WakeOnLanResponse{
			Success:      false,
			MacAddr:      mac,
			Interface:    iface,
			ErrorMessage: err.Error(),
		}), nil
	}
	s.recordAudit("wake_on_lan", res.MAC, "sent magic packet via "+res.BroadcastAddr)
	return connect.NewResponse(&lanpilotv1.WakeOnLanResponse{
		Success:       true,
		MacAddr:       res.MAC,
		BroadcastAddr: res.BroadcastAddr,
		Interface:     res.Interface,
	}), nil
}
