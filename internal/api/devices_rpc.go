package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"connectrpc.com/connect"
	lanpilotv1 "github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1"
	"github.com/blesswinsamuel/lanpilot/internal/lanpilot"
	"github.com/blesswinsamuel/lanpilot/internal/lanpilot/oui"
	"github.com/blesswinsamuel/lanpilot/internal/networkmgr"
	"github.com/blesswinsamuel/lanpilot/internal/tsdb"
)

type deviceBuilder struct {
	leasesByIP   map[string]lanpilot.DHCPLease
	leasesByMAC  map[string]lanpilot.DHCPLease
	cfgByIP      map[string]networkmgr.Device
	cfgByMAC     map[string]networkmgr.Device
	ipToHostname map[string]string
	policyIdx    runtimePolicyIndex
}

func (s *LanpilotService) newDeviceBuilder(
	nowTime time.Time,
	persistedDevices []tsdb.PersistedDevice,
	leasesByIP map[string]lanpilot.DHCPLease,
	leasesByMAC map[string]lanpilot.DHCPLease,
	configDevices []networkmgr.Device,
) deviceBuilder {
	ipToHostname := make(map[string]string, len(persistedDevices)+len(leasesByIP)+len(configDevices))
	for _, pd := range persistedDevices {
		if pd.Hostname != "" && pd.IPAddr != "" {
			ipToHostname[pd.IPAddr] = pd.Hostname
		}
	}
	for ip, lease := range leasesByIP {
		if lease.Hostname != "" {
			if _, exists := ipToHostname[ip]; !exists {
				ipToHostname[ip] = lease.Hostname
			}
		}
	}
	cfgByIP := make(map[string]networkmgr.Device, len(configDevices))
	cfgByMAC := make(map[string]networkmgr.Device, len(configDevices))
	for _, cd := range configDevices {
		if cd.IP != "" {
			cfgByIP[cd.IP] = cd
			if cd.Name != "" {
				ipToHostname[cd.IP] = cd.Name
			}
		}
		if cd.MAC != "" {
			cfgByMAC[strings.ToLower(cd.MAC)] = cd
		}
	}

	var activeOverrides []tsdb.DeviceOverride
	var schedules []tsdb.TagSchedule
	if s.tsdbDB != nil {
		activeOverrides, _ = s.tsdbDB.ListActiveOverrides(nowTime)
		schedules, _ = s.tsdbDB.ListSchedules()
	}
	runtimeTags := ComputeRuntimeTagOverridesWith(nowTime, configDevices, schedules, activeOverrides)

	return deviceBuilder{
		leasesByIP:   leasesByIP,
		leasesByMAC:  leasesByMAC,
		cfgByIP:      cfgByIP,
		cfgByMAC:     cfgByMAC,
		ipToHostname: ipToHostname,
		policyIdx:    newRuntimePolicyIndex(activeOverrides, runtimeTags),
	}
}

func (b deviceBuilder) build(
	ip, mac, rawHostname, iface, status string,
	firstSeen, lastSeen int64,
	arpInfo *lanpilotv1.ArpInfo,
	rate tsdb.DeviceRate,
	pu *tsdb.DevicePeriodUsage,
	includeDetails bool,
) *lanpilotv1.Device {
	lMAC := strings.ToLower(strings.TrimSpace(mac))
	var matchedCfg *networkmgr.Device
	if cd, ok := b.cfgByIP[ip]; ok {
		matchedCfg = &cd
	} else if lMAC != "" && lMAC != "00:00:00:00:00:00" {
		if cd, ok := b.cfgByMAC[lMAC]; ok {
			matchedCfg = &cd
		}
	}

	var tags, configHostnames []string
	var vlan, configName, configId string
	isConfigured := matchedCfg != nil
	if matchedCfg != nil {
		tags = matchedCfg.Tags
		vlan = matchedCfg.Vlan
		configName = matchedCfg.Name
		configId = matchedCfg.ID
		configHostnames = matchedCfg.Hostnames
	}

	var dhcpLeaseProto *lanpilotv1.DhcpLeaseInfo
	var lease lanpilot.DHCPLease
	var hasLease bool
	if b.leasesByIP != nil {
		lease, hasLease = b.leasesByIP[ip]
	}
	if !hasLease && b.leasesByMAC != nil && lMAC != "" && lMAC != "00:00:00:00:00:00" {
		lease, hasLease = b.leasesByMAC[lMAC]
	}
	if hasLease {
		dhcpLeaseProto = &lanpilotv1.DhcpLeaseInfo{
			Hostname:   lease.Hostname,
			ClientId:   lease.ClientID,
			ExpireUnix: lease.Expire.Unix(),
		}
	}

	displayHostname := rawHostname
	if configName != "" {
		displayHostname = configName
	} else if matchedCfg != nil && len(matchedCfg.Hostnames) > 0 {
		displayHostname = matchedCfg.Hostnames[0]
	} else if dhcpLeaseProto != nil && dhcpLeaseProto.Hostname != "" {
		displayHostname = dhcpLeaseProto.Hostname
	}

	var puDl, puUl, puWanDl, puWanUl, puLanDl, puLanUl uint64
	if pu != nil {
		puDl, puUl = pu.DownloadBytes, pu.UploadBytes
		puWanDl, puWanUl = pu.WanDownloadBytes, pu.WanUploadBytes
		puLanDl, puLanUl = pu.LanDownloadBytes, pu.LanUploadBytes
	}

	vendor := ""
	if lMAC != "" && lMAC != "00:00:00:00:00:00" {
		vendor = oui.Vendor(lMAC)
	}

	var protoList []*lanpilotv1.ProtocolTraffic
	var peerList []*lanpilotv1.PeerTraffic
	if includeDetails {
		seenProtos := make(map[string]bool, len(rate.Protocols))
		protoList = make([]*lanpilotv1.ProtocolTraffic, 0, len(rate.Protocols))
		for _, p := range rate.Protocols {
			seenProtos[p.Protocol] = true
			dlBytes, ulBytes := p.DownloadBytes, p.UploadBytes
			if pu != nil && pu.Protocols != nil {
				if protoUsage, ok := pu.Protocols[p.Protocol]; ok {
					dlBytes, ulBytes = protoUsage.DownloadBytes, protoUsage.UploadBytes
				} else {
					dlBytes, ulBytes = 0, 0
				}
			}
			protoList = append(protoList, &lanpilotv1.ProtocolTraffic{
				Protocol: p.Protocol,
				Traffic: &lanpilotv1.DirectionalTraffic{
					DownloadBytes:         dlBytes,
					UploadBytes:           ulBytes,
					DownloadPackets:       p.DownloadPackets,
					UploadPackets:         p.UploadPackets,
					DownloadBytesPerSec:   p.DownloadBytesPerSec,
					UploadBytesPerSec:     p.UploadBytesPerSec,
					DownloadPacketsPerSec: p.DownloadPacketsPerSec,
					UploadPacketsPerSec:   p.UploadPacketsPerSec,
				},
			})
		}
		if pu != nil && pu.Protocols != nil {
			for protoName, protoUsage := range pu.Protocols {
				if !seenProtos[protoName] {
					protoList = append(protoList, &lanpilotv1.ProtocolTraffic{
						Protocol: protoName,
						Traffic: &lanpilotv1.DirectionalTraffic{
							DownloadBytes: protoUsage.DownloadBytes,
							UploadBytes:   protoUsage.UploadBytes,
						},
					})
				}
			}
		}
		sort.Slice(protoList, func(a, b int) bool {
			ta := protoList[a].Traffic.DownloadBytes + protoList[a].Traffic.UploadBytes
			tb := protoList[b].Traffic.DownloadBytes + protoList[b].Traffic.UploadBytes
			if ta != tb {
				return ta > tb
			}
			return protoList[a].Protocol < protoList[b].Protocol
		})

		seenPeers := make(map[string]bool, len(rate.Peers))
		peerList = make([]*lanpilotv1.PeerTraffic, 0, len(rate.Peers))
		for _, pr := range rate.Peers {
			seenPeers[pr.IPAddr] = true
			dlBytes, ulBytes := pr.BytesReceived, pr.BytesSent
			if pu != nil && pu.Peers != nil {
				if peerUsage, ok := pu.Peers[pr.IPAddr]; ok {
					dlBytes, ulBytes = peerUsage.BytesReceived, peerUsage.BytesSent
				} else {
					dlBytes, ulBytes = 0, 0
				}
			}
			peerList = append(peerList, &lanpilotv1.PeerTraffic{
				IpAddr:   pr.IPAddr,
				Hostname: b.ipToHostname[pr.IPAddr],
				Traffic: &lanpilotv1.DirectionalTraffic{
					DownloadBytes:         dlBytes,
					UploadBytes:           ulBytes,
					DownloadPackets:       pr.PacketsReceived,
					UploadPackets:         pr.PacketsSent,
					DownloadBytesPerSec:   pr.DownloadBytesPerSec,
					UploadBytesPerSec:     pr.UploadBytesPerSec,
					DownloadPacketsPerSec: pr.DownloadPacketsPerSec,
					UploadPacketsPerSec:   pr.UploadPacketsPerSec,
				},
			})
		}
		if pu != nil && pu.Peers != nil {
			for peerIP, peerUsage := range pu.Peers {
				if !seenPeers[peerIP] {
					peerList = append(peerList, &lanpilotv1.PeerTraffic{
						IpAddr:   peerIP,
						Hostname: b.ipToHostname[peerIP],
						Traffic: &lanpilotv1.DirectionalTraffic{
							DownloadBytes: peerUsage.BytesReceived,
							UploadBytes:   peerUsage.BytesSent,
						},
					})
				}
			}
		}
		sort.Slice(peerList, func(a, b int) bool {
			ta := peerList[a].Traffic.DownloadBytes + peerList[a].Traffic.UploadBytes
			tb := peerList[b].Traffic.DownloadBytes + peerList[b].Traffic.UploadBytes
			if ta != tb {
				return ta > tb
			}
			return peerList[a].IpAddr < peerList[b].IpAddr
		})
	}

	effTags, isPaused, matchedOvs := b.policyIdx.resolve(tags, lMAC, ip)
	return &lanpilotv1.Device{
		IpAddr:        ip,
		MacAddr:       lMAC,
		Hostname:      displayHostname,
		Interface:     iface,
		Status:        status,
		FirstSeenUnix: firstSeen,
		LastSeenUnix:  lastSeen,
		Arp:           arpInfo,
		Total: &lanpilotv1.DirectionalTraffic{
			DownloadBytes:         puDl,
			UploadBytes:           puUl,
			DownloadBytesPerSec:   rate.DownloadBytesPerSec,
			UploadBytesPerSec:     rate.UploadBytesPerSec,
			DownloadPacketsPerSec: rate.DownloadPacketsPerSec,
			UploadPacketsPerSec:   rate.UploadPacketsPerSec,
		},
		Wan: &lanpilotv1.DirectionalTraffic{
			DownloadBytes:         puWanDl,
			UploadBytes:           puWanUl,
			DownloadBytesPerSec:   rate.WanDownloadBytesPerSec,
			UploadBytesPerSec:     rate.WanUploadBytesPerSec,
			DownloadPacketsPerSec: rate.WanDownloadPacketsPerSec,
			UploadPacketsPerSec:   rate.WanUploadPacketsPerSec,
		},
		Lan: &lanpilotv1.DirectionalTraffic{
			DownloadBytes:         puLanDl,
			UploadBytes:           puLanUl,
			DownloadBytesPerSec:   rate.LanDownloadBytesPerSec,
			UploadBytesPerSec:     rate.LanUploadBytesPerSec,
			DownloadPacketsPerSec: rate.LanDownloadPacketsPerSec,
			UploadPacketsPerSec:   rate.LanUploadPacketsPerSec,
		},
		Protocols:       protoList,
		Peers:           peerList,
		Vendor:          vendor,
		DhcpLease:       dhcpLeaseProto,
		Tags:            tags,
		Vlan:            vlan,
		ConfigName:      configName,
		ConfigId:        configId,
		ConfigHostnames: configHostnames,
		IsConfigured:    isConfigured,
		EffectiveTags:   effTags,
		IsPaused:        isPaused,
		ActiveOverrides: matchedOvs,
	}
}

func (s *LanpilotService) ListDevices(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListDevicesRequest],
) (*connect.Response[lanpilotv1.ListDevicesResponse], error) {
	var rawDevices []lanpilot.ArpDeviceEntry
	if s.arpCollector != nil {
		rawDevices = s.arpCollector.GetDevices()
	}
	var deviceRates map[string]tsdb.DeviceRate
	if s.sampler != nil {
		deviceRates = s.sampler.GetDeviceRates()
	}

	var leasesByIP, leasesByMAC map[string]lanpilot.DHCPLease
	if s.dhcpReader != nil {
		leasesByIP, leasesByMAC, _ = s.dhcpReader.GetLeasesMap()
	}

	var persistedDevices []tsdb.PersistedDevice
	if s.tsdbDB != nil {
		persistedDevices, _ = s.tsdbDB.GetPersistedDevices()
	}
	persistedByMAC := make(map[string]tsdb.PersistedDevice, len(persistedDevices))
	for _, pd := range persistedDevices {
		persistedByMAC[strings.ToLower(pd.HWAddr)] = pd
	}

	from := req.Msg.FromUnix
	to := req.Msg.ToUnix
	if to <= 0 {
		to = time.Now().Unix()
	}
	if from <= 0 {
		from = to - 86400
	}
	var periodUsage map[string]*tsdb.DevicePeriodUsage
	if s.tsdbDB != nil {
		periodUsage, _ = s.tsdbDB.GetDeviceSummaryUsageByPeriod(from, to)
	}

	var configDevices []networkmgr.Device
	if s.networkMgr != nil {
		configDevices = s.networkMgr.GetDevices()
	}

	nowTime := time.Now()
	now := nowTime.Unix()
	builder := s.newDeviceBuilder(nowTime, persistedDevices, leasesByIP, leasesByMAC, configDevices)

	seenMACs := make(map[string]bool)
	seenIPs := make(map[string]bool)
	devices := make([]*lanpilotv1.Device, 0, len(rawDevices)+len(persistedDevices)+len(configDevices))

	for _, d := range rawDevices {
		lMAC := strings.ToLower(d.HWAddr)
		if lMAC != "" && lMAC != "00:00:00:00:00:00" {
			seenMACs[lMAC] = true
		}
		if d.IPAddr != "" {
			seenIPs[d.IPAddr] = true
		}

		status := "active"
		if d.Flag == 0 || !d.IsValid {
			status = "unreachable"
		} else if d.Flag&4 != 0 {
			status = "static"
		}

		firstSeen, lastSeen := now, now
		rawHostname := ""
		if pd, ok := persistedByMAC[lMAC]; ok {
			firstSeen = pd.FirstSeen.Unix()
			lastSeen = pd.LastSeen.Unix()
			rawHostname = pd.Hostname
		}

		devices = append(devices, builder.build(
			d.IPAddr, lMAC, rawHostname, d.Device, status,
			firstSeen, lastSeen,
			&lanpilotv1.ArpInfo{Flags: d.Flag, IsValid: d.IsValid, Interface: d.Device},
			deviceRates[d.IPAddr], periodUsage[d.IPAddr],
			false,
		))
	}

	for _, pd := range persistedDevices {
		lMAC := strings.ToLower(pd.HWAddr)
		if seenMACs[lMAC] || (lMAC == "" && seenIPs[pd.IPAddr]) {
			continue
		}
		seenMACs[lMAC] = true
		if pd.IPAddr != "" {
			seenIPs[pd.IPAddr] = true
		}
		devices = append(devices, builder.build(
			pd.IPAddr, lMAC, pd.Hostname, pd.Device, "offline",
			pd.FirstSeen.Unix(), pd.LastSeen.Unix(), nil,
			deviceRates[pd.IPAddr], periodUsage[pd.IPAddr],
			false,
		))
	}

	for _, cd := range configDevices {
		lMAC := strings.ToLower(cd.MAC)
		if (lMAC != "" && seenMACs[lMAC]) || (cd.IP != "" && seenIPs[cd.IP]) {
			continue
		}
		if lMAC != "" {
			seenMACs[lMAC] = true
		}
		if cd.IP != "" {
			seenIPs[cd.IP] = true
		}
		devices = append(devices, builder.build(
			cd.IP, lMAC, cd.Name, "", "offline",
			0, 0, nil, tsdb.DeviceRate{}, nil,
			false,
		))
	}

	sort.Slice(devices, func(i, j int) bool {
		iOnline := devices[i].Status == "active" || devices[i].Status == "static"
		jOnline := devices[j].Status == "active" || devices[j].Status == "static"
		if iOnline != jOnline {
			return iOnline
		}
		if iOnline {
			var iBytes, jBytes uint64
			if devices[i].Total != nil {
				iBytes = devices[i].Total.DownloadBytes
			}
			if devices[j].Total != nil {
				jBytes = devices[j].Total.DownloadBytes
			}
			if iBytes != jBytes {
				return iBytes > jBytes
			}
		} else if devices[i].LastSeenUnix != devices[j].LastSeenUnix {
			return devices[i].LastSeenUnix > devices[j].LastSeenUnix
		}
		if devices[i].IpAddr != devices[j].IpAddr {
			return devices[i].IpAddr < devices[j].IpAddr
		}
		return devices[i].MacAddr < devices[j].MacAddr
	})

	return connect.NewResponse(&lanpilotv1.ListDevicesResponse{Devices: devices}), nil
}

func (s *LanpilotService) GetDevice(
	ctx context.Context,
	req *connect.Request[lanpilotv1.GetDeviceRequest],
) (*connect.Response[lanpilotv1.GetDeviceResponse], error) {
	ip := strings.TrimSpace(req.Msg.IpAddr)
	if ip == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("ip_addr is required"))
	}

	from := req.Msg.FromUnix
	to := req.Msg.ToUnix
	if to <= 0 {
		to = time.Now().Unix()
	}
	if from <= 0 {
		from = to - 86400
	}

	var rawDevices []lanpilot.ArpDeviceEntry
	if s.arpCollector != nil {
		rawDevices = s.arpCollector.GetDevices()
	}
	var leasesByIP, leasesByMAC map[string]lanpilot.DHCPLease
	if s.dhcpReader != nil {
		leasesByIP, leasesByMAC, _ = s.dhcpReader.GetLeasesMap()
	}
	var persistedDevices []tsdb.PersistedDevice
	if s.tsdbDB != nil {
		persistedDevices, _ = s.tsdbDB.GetPersistedDevices()
	}
	var configDevices []networkmgr.Device
	if s.networkMgr != nil {
		configDevices = s.networkMgr.GetDevices()
	}

	var rate tsdb.DeviceRate
	if s.sampler != nil {
		rate = s.sampler.GetDeviceRates()[ip]
	}
	var pu *tsdb.DevicePeriodUsage
	if s.tsdbDB != nil {
		pu, _ = s.tsdbDB.GetDeviceDetailUsageByPeriod(ip, from, to)
	}

	nowTime := time.Now()
	now := nowTime.Unix()
	builder := s.newDeviceBuilder(nowTime, persistedDevices, leasesByIP, leasesByMAC, configDevices)

	persistedByMAC := make(map[string]tsdb.PersistedDevice, len(persistedDevices))
	var matchedPersisted *tsdb.PersistedDevice
	for i := range persistedDevices {
		pd := &persistedDevices[i]
		persistedByMAC[strings.ToLower(pd.HWAddr)] = *pd
		if pd.IPAddr == ip && matchedPersisted == nil {
			matchedPersisted = pd
		}
	}

	for _, d := range rawDevices {
		if d.IPAddr != ip {
			continue
		}
		lMAC := strings.ToLower(d.HWAddr)
		status := "active"
		if d.Flag == 0 || !d.IsValid {
			status = "unreachable"
		} else if d.Flag&4 != 0 {
			status = "static"
		}
		firstSeen, lastSeen := now, now
		rawHostname := ""
		if pd, ok := persistedByMAC[lMAC]; ok {
			firstSeen = pd.FirstSeen.Unix()
			lastSeen = pd.LastSeen.Unix()
			rawHostname = pd.Hostname
		}
		dev := builder.build(
			d.IPAddr, lMAC, rawHostname, d.Device, status,
			firstSeen, lastSeen,
			&lanpilotv1.ArpInfo{Flags: d.Flag, IsValid: d.IsValid, Interface: d.Device},
			rate, pu, true,
		)
		return connect.NewResponse(&lanpilotv1.GetDeviceResponse{Device: dev}), nil
	}

	if matchedPersisted != nil {
		dev := builder.build(
			matchedPersisted.IPAddr, strings.ToLower(matchedPersisted.HWAddr),
			matchedPersisted.Hostname, matchedPersisted.Device, "offline",
			matchedPersisted.FirstSeen.Unix(), matchedPersisted.LastSeen.Unix(), nil,
			rate, pu, true,
		)
		return connect.NewResponse(&lanpilotv1.GetDeviceResponse{Device: dev}), nil
	}

	for _, cd := range configDevices {
		if cd.IP == ip {
			dev := builder.build(
				cd.IP, strings.ToLower(cd.MAC), cd.Name, "", "offline",
				0, 0, nil, rate, pu, true,
			)
			return connect.NewResponse(&lanpilotv1.GetDeviceResponse{Device: dev}), nil
		}
	}

	return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("device %q not found", ip))
}

func (s *LanpilotService) ListConfigDevices(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListConfigDevicesRequest],
) (*connect.Response[lanpilotv1.ListConfigDevicesResponse], error) {
	if s.networkMgr == nil {
		return connect.NewResponse(&lanpilotv1.ListConfigDevicesResponse{}), nil
	}
	devs := s.networkMgr.GetDevices()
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
	if s.networkMgr == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("network manager not configured"))
	}
	d := req.Msg.Device
	if d == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("device is required"))
	}
	dev := networkmgr.Device{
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
	err := s.networkMgr.UpsertDeviceByID(req.Msg.OriginalId, dev)
	if err != nil {
		code := connect.CodeInvalidArgument
		if strings.Contains(err.Error(), "dnsmasq") || strings.Contains(err.Error(), "nftables") {
			code = connect.CodeInternal
		}
		return nil, connect.NewError(code, err)
	}
	rs := reloadStatusToProto(s.networkMgr.GetReloadStatus())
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
		ReloadStatus: rs,
	}), nil
}

func (s *LanpilotService) DeleteConfigDevice(
	ctx context.Context,
	req *connect.Request[lanpilotv1.DeleteConfigDeviceRequest],
) (*connect.Response[lanpilotv1.DeleteConfigDeviceResponse], error) {
	if s.networkMgr == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("network manager not configured"))
	}
	if err := s.networkMgr.DeleteDevice(req.Msg.Id); err != nil {
		code := connect.CodeInternal
		if strings.Contains(err.Error(), "not found") {
			code = connect.CodeNotFound
		}
		return nil, connect.NewError(code, err)
	}
	s.recordAudit("delete_device", req.Msg.Id, "deleted device reservation")
	return connect.NewResponse(&lanpilotv1.DeleteConfigDeviceResponse{
		Success:      true,
		ReloadStatus: reloadStatusToProto(s.networkMgr.GetReloadStatus()),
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
	count := int(req.Msg.PacketCount)
	if count <= 0 {
		count = 4
	}
	if count > 20 {
		count = 20
	}

	stats := lanpilot.PingHost(ctx, ip, count, 2*time.Second)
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

func (s *LanpilotService) WakeOnLan(
	ctx context.Context,
	req *connect.Request[lanpilotv1.WakeOnLanRequest],
) (*connect.Response[lanpilotv1.WakeOnLanResponse], error) {
	mac := strings.TrimSpace(req.Msg.MacAddr)
	ip := strings.TrimSpace(req.Msg.IpAddr)
	iface := strings.TrimSpace(req.Msg.Interface)

	if mac == "" && ip != "" {
		if s.arpCollector != nil {
			for _, dev := range s.arpCollector.GetDevices() {
				if dev.IPAddr == ip && dev.HWAddr != "" && dev.HWAddr != "00:00:00:00:00:00" {
					mac = dev.HWAddr
					if iface == "" && dev.Device != "" {
						iface = dev.Device
					}
					break
				}
			}
		}
		if mac == "" && s.dhcpReader != nil {
			leasesByIP, _, _ := s.dhcpReader.GetLeasesMap()
			if lease, ok := leasesByIP[ip]; ok && lease.MACAddr != "" {
				mac = lease.MACAddr
			}
		}
		if mac == "" && s.tsdbDB != nil {
			persisted, _ := s.tsdbDB.GetPersistedDevices()
			for _, pd := range persisted {
				if pd.IPAddr == ip && pd.HWAddr != "" && pd.HWAddr != "00:00:00:00:00:00" {
					mac = pd.HWAddr
					if iface == "" && pd.Device != "" {
						iface = pd.Device
					}
					break
				}
			}
		}
	}

	if iface == "" {
		if mac != "" && s.arpCollector != nil {
			for _, dev := range s.arpCollector.GetDevices() {
				if strings.EqualFold(dev.HWAddr, mac) && dev.Device != "" {
					iface = dev.Device
					break
				}
			}
		}
		if iface == "" {
			iface = s.interfaceName
		}
	}

	if mac == "" {
		return connect.NewResponse(&lanpilotv1.WakeOnLanResponse{
			Success:      false,
			ErrorMessage: "A valid MAC address is required for Wake-on-LAN",
		}), nil
	}

	res, err := lanpilot.SendWakeOnLan(mac, ip, iface, s.lanSubnetCIDR)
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
