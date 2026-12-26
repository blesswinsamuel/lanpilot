package device

import (
	"sort"
	"strings"
	"time"

	"github.com/blesswinsamuel/lanpilot/internal/collector/dhcp"
	"github.com/blesswinsamuel/lanpilot/internal/collector/neigh"
	"github.com/blesswinsamuel/lanpilot/internal/collector/oui"
	"github.com/blesswinsamuel/lanpilot/internal/policy"
	"github.com/blesswinsamuel/lanpilot/internal/sampler"
	"github.com/blesswinsamuel/lanpilot/internal/store"
)

// View is the merged domain representation of a LAN device across ARP, DHCP, config,
// historical store usage, live rates, and runtime policy overrides.
type View struct {
	IPAddr        string
	MACAddr       string
	Hostname      string
	Interface     string
	Status        string // "active", "static", "unreachable", "offline"
	FirstSeenUnix int64
	LastSeenUnix  int64

	ArpFlags   int64
	ArpValid   bool
	ArpIface   string
	HasArpInfo bool

	Vendor string

	LeaseHostname string
	LeaseClientID string
	LeaseExpire   int64
	HasLease      bool

	Tags            []string
	Vlan            string
	ConfigName      string
	ConfigID        string
	ConfigHostnames []string
	IsConfigured    bool

	EffectiveTags   []string
	IsPaused        bool
	ActiveOverrides []store.DeviceOverride

	Usage     store.DevicePeriodUsage
	Rate      sampler.DeviceRate
	Protocols []ProtocolView
	Peers     []PeerView
}

type ProtocolView struct {
	Protocol   string
	RxBytes    uint64
	TxBytes    uint64
	RxPackets  uint64
	TxPackets  uint64
	RxBps      float64
	TxBps      float64
	RxPps      float64
	TxPps      float64
}

type PeerView struct {
	IPAddr    string
	Hostname  string
	RxBytes   uint64
	TxBytes   uint64
	RxPackets uint64
	TxPackets uint64
	RxBps     float64
	TxBps     float64
	RxPps     float64
	TxPps     float64
}

// Service merges device identity, live telemetry, historical usage, and effective policy.
type Service struct {
	neigh   *neigh.ArpCollector
	dhcp    dhcp.DHCPLeaseReader
	store   *store.Store
	sampler *sampler.Sampler
	policy  *policy.Manager
}

func NewService(
	nc *neigh.ArpCollector,
	dr dhcp.DHCPLeaseReader,
	st *store.Store,
	smp *sampler.Sampler,
	pm *policy.Manager,
) *Service {
	return &Service{
		neigh:   nc,
		dhcp:    dr,
		store:   st,
		sampler: smp,
		policy:  pm,
	}
}

type snapshot struct {
	now          time.Time
	rawDevices   []neigh.ArpDeviceEntry
	persisted    []store.PersistedDevice
	cfgDevices   []policy.Device
	leasesByIP   map[string]dhcp.DHCPLease
	leasesByMAC  map[string]dhcp.DHCPLease
	cfgByIP      map[string]policy.Device
	cfgByMAC     map[string]policy.Device
	ipToHostname map[string]string
	persByMAC    map[string]store.PersistedDevice
	tagsByMAC    map[string][]policy.TagOverride
	tagsByIP     map[string][]policy.TagOverride
	ovsByMAC     map[string][]store.DeviceOverride
	ovsByIP      map[string][]store.DeviceOverride
	rates        map[string]sampler.DeviceRate
}

func (s *Service) captureSnapshot(now time.Time) snapshot {
	sn := snapshot{
		now:          now,
		ipToHostname: make(map[string]string),
		cfgByIP:      make(map[string]policy.Device),
		cfgByMAC:     make(map[string]policy.Device),
		persByMAC:    make(map[string]store.PersistedDevice),
		tagsByMAC:    make(map[string][]policy.TagOverride),
		tagsByIP:     make(map[string][]policy.TagOverride),
		ovsByMAC:     make(map[string][]store.DeviceOverride),
		ovsByIP:      make(map[string][]store.DeviceOverride),
	}
	if s.neigh != nil {
		sn.rawDevices = s.neigh.GetDevices()
	}
	if s.dhcp != nil {
		sn.leasesByIP, sn.leasesByMAC, _ = s.dhcp.GetLeasesMap()
	}
	if s.store != nil {
		sn.persisted, _ = s.store.GetPersistedDevices()
	}
	if s.policy != nil {
		sn.cfgDevices = s.policy.GetDevices()
	}
	if s.sampler != nil {
		sn.rates = s.sampler.GetDeviceRates()
	}

	for _, pd := range sn.persisted {
		sn.persByMAC[strings.ToLower(pd.HWAddr)] = pd
		if pd.Hostname != "" && pd.IPAddr != "" {
			sn.ipToHostname[pd.IPAddr] = pd.Hostname
		}
	}
	for ip, l := range sn.leasesByIP {
		if l.Hostname != "" {
			if _, exists := sn.ipToHostname[ip]; !exists {
				sn.ipToHostname[ip] = l.Hostname
			}
		}
	}
	for _, cd := range sn.cfgDevices {
		if cd.IP != "" {
			sn.cfgByIP[cd.IP] = cd
			if cd.Name != "" {
				sn.ipToHostname[cd.IP] = cd.Name
			}
		}
		if cd.MAC != "" {
			sn.cfgByMAC[strings.ToLower(cd.MAC)] = cd
		}
	}

	var activeOvs []store.DeviceOverride
	var schedules []store.TagSchedule
	if s.store != nil {
		activeOvs, _ = s.store.ListActiveOverrides(now)
		schedules, _ = s.store.ListSchedules()
	}
	runtimeTags := policy.ComputeTagOverrides(now, sn.cfgDevices, schedules, activeOvs)
	for _, rt := range runtimeTags {
		if m := strings.ToLower(strings.TrimSpace(rt.MAC)); m != "" {
			sn.tagsByMAC[m] = append(sn.tagsByMAC[m], rt)
		}
		if ip := strings.TrimSpace(rt.IP); ip != "" {
			sn.tagsByIP[ip] = append(sn.tagsByIP[ip], rt)
		}
	}
	for _, ov := range activeOvs {
		if m := strings.ToLower(strings.TrimSpace(ov.MAC)); m != "" {
			sn.ovsByMAC[m] = append(sn.ovsByMAC[m], ov)
		}
		if ip := strings.TrimSpace(ov.IP); ip != "" {
			sn.ovsByIP[ip] = append(sn.ovsByIP[ip], ov)
		}
	}
	return sn
}

func (sn snapshot) build(
	ip, mac, rawHostname, iface, status string,
	firstSeen, lastSeen int64,
	hasArp bool, arpFlags int64, arpValid bool, arpIface string,
	usage store.DevicePeriodUsage,
	includeDetails bool,
) View {
	lMAC := strings.ToLower(strings.TrimSpace(mac))
	v := View{
		IPAddr:        ip,
		MACAddr:       lMAC,
		Interface:     iface,
		Status:        status,
		FirstSeenUnix: firstSeen,
		LastSeenUnix:  lastSeen,
		HasArpInfo:    hasArp,
		ArpFlags:      arpFlags,
		ArpValid:      arpValid,
		ArpIface:      arpIface,
		Usage:         usage,
		Rate:          sn.rates[ip],
	}

	var matchedCfg *policy.Device
	if cd, ok := sn.cfgByIP[ip]; ok {
		matchedCfg = &cd
	} else if lMAC != "" && lMAC != "00:00:00:00:00:00" {
		if cd, ok := sn.cfgByMAC[lMAC]; ok {
			matchedCfg = &cd
		}
	}
	if matchedCfg != nil {
		v.IsConfigured = true
		v.Tags = matchedCfg.Tags
		v.Vlan = matchedCfg.Vlan
		v.ConfigName = matchedCfg.Name
		v.ConfigID = matchedCfg.ID
		v.ConfigHostnames = matchedCfg.Hostnames
	}

	var lease dhcp.DHCPLease
	var hasLease bool
	if sn.leasesByIP != nil {
		lease, hasLease = sn.leasesByIP[ip]
	}
	if !hasLease && sn.leasesByMAC != nil && lMAC != "" && lMAC != "00:00:00:00:00:00" {
		lease, hasLease = sn.leasesByMAC[lMAC]
	}
	if hasLease {
		v.HasLease = true
		v.LeaseHostname = lease.Hostname
		v.LeaseClientID = lease.ClientID
		v.LeaseExpire = lease.Expire.Unix()
	}

	switch {
	case v.ConfigName != "":
		v.Hostname = v.ConfigName
	case len(v.ConfigHostnames) > 0:
		v.Hostname = v.ConfigHostnames[0]
	case v.HasLease && v.LeaseHostname != "":
		v.Hostname = v.LeaseHostname
	default:
		v.Hostname = rawHostname
	}

	if lMAC != "" && lMAC != "00:00:00:00:00:00" {
		v.Vendor = oui.Vendor(lMAC)
	}

	var relTags []policy.TagOverride
	if lMAC != "" {
		relTags = append(relTags, sn.tagsByMAC[lMAC]...)
	}
	if ip != "" {
		relTags = append(relTags, sn.tagsByIP[ip]...)
	}
	v.EffectiveTags = policy.ComputeEffectiveTags(v.Tags, lMAC, ip, relTags)
	for _, t := range v.EffectiveTags {
		if t == "paused" {
			v.IsPaused = true
			break
		}
	}

	macOvs := sn.ovsByMAC[lMAC]
	ipOvs := sn.ovsByIP[ip]
	if len(macOvs) == 0 {
		v.ActiveOverrides = ipOvs
	} else if len(ipOvs) == 0 {
		v.ActiveOverrides = macOvs
	} else {
		seen := make(map[int64]bool, len(macOvs)+len(ipOvs))
		for _, ov := range append(append([]store.DeviceOverride(nil), macOvs...), ipOvs...) {
			if !seen[ov.ID] {
				seen[ov.ID] = true
				v.ActiveOverrides = append(v.ActiveOverrides, ov)
			}
		}
	}

	if includeDetails {
		v.Protocols = mergeProtocols(v.Rate.Protocols, usage.Protocols)
		v.Peers = mergePeers(v.Rate.Peers, sn.ipToHostname)
	}
	return v
}

func mergeProtocols(live []sampler.ProtocolStats, hist map[string]store.ProtoUsage) []ProtocolView {
	seen := make(map[string]bool, len(live))
	out := make([]ProtocolView, 0, len(live)+len(hist))
	for _, p := range live {
		seen[p.Protocol] = true
		rx, tx := p.DownloadBytes, p.UploadBytes
		if hist != nil {
			h := hist[p.Protocol]
			rx, tx = h.RxBytes, h.TxBytes
		}
		out = append(out, ProtocolView{
			Protocol:  p.Protocol,
			RxBytes:   rx,
			TxBytes:   tx,
			RxPackets: p.DownloadPackets,
			TxPackets: p.UploadPackets,
			RxBps:     p.DownloadBytesPerSec,
			TxBps:     p.UploadBytesPerSec,
			RxPps:     p.DownloadPacketsPerSec,
			TxPps:     p.UploadPacketsPerSec,
		})
	}
	for name, h := range hist {
		if !seen[name] {
			out = append(out, ProtocolView{Protocol: name, RxBytes: h.RxBytes, TxBytes: h.TxBytes})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		ti, tj := out[i].RxBytes+out[i].TxBytes, out[j].RxBytes+out[j].TxBytes
		if ti != tj {
			return ti > tj
		}
		return out[i].Protocol < out[j].Protocol
	})
	return out
}

func mergePeers(live []sampler.PeerTrafficStat, hostnames map[string]string) []PeerView {
	out := make([]PeerView, len(live))
	for i, p := range live {
		out[i] = PeerView{
			IPAddr:    p.IPAddr,
			Hostname:  hostnames[p.IPAddr],
			RxBytes:   p.BytesReceived,
			TxBytes:   p.BytesSent,
			RxPackets: p.PacketsReceived,
			TxPackets: p.PacketsSent,
			RxBps:     p.DownloadBytesPerSec,
			TxBps:     p.UploadBytesPerSec,
			RxPps:     p.DownloadPacketsPerSec,
			TxPps:     p.UploadPacketsPerSec,
		}
	}
	return out
}

// List returns all active, historical, and configured LAN devices joined with usage and policy.
func (s *Service) List(fromUnix, toUnix int64) []View {
	nowTime := time.Now()
	now := nowTime.Unix()
	sn := s.captureSnapshot(nowTime)

	var periodUsage map[string]store.DevicePeriodUsage
	if s.store != nil {
		periodUsage, _ = s.store.GetDeviceSummaryUsage(fromUnix, toUnix)
	}

	seenMACs := make(map[string]bool)
	seenIPs := make(map[string]bool)
	out := make([]View, 0, len(sn.rawDevices)+len(sn.persisted)+len(sn.cfgDevices))

	for _, d := range sn.rawDevices {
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
		rawHost := ""
		if pd, ok := sn.persByMAC[lMAC]; ok {
			firstSeen = pd.FirstSeen.Unix()
			lastSeen = pd.LastSeen.Unix()
			rawHost = pd.Hostname
		}
		out = append(out, sn.build(d.IPAddr, lMAC, rawHost, d.Device, status, firstSeen, lastSeen, true, d.Flag, d.IsValid, d.Device, periodUsage[d.IPAddr], false))
	}

	for _, pd := range sn.persisted {
		lMAC := strings.ToLower(pd.HWAddr)
		if seenMACs[lMAC] || (lMAC == "" && seenIPs[pd.IPAddr]) {
			continue
		}
		seenMACs[lMAC] = true
		if pd.IPAddr != "" {
			seenIPs[pd.IPAddr] = true
		}
		out = append(out, sn.build(pd.IPAddr, lMAC, pd.Hostname, pd.Device, "offline", pd.FirstSeen.Unix(), pd.LastSeen.Unix(), false, 0, false, "", periodUsage[pd.IPAddr], false))
	}

	for _, cd := range sn.cfgDevices {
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
		out = append(out, sn.build(cd.IP, lMAC, cd.Name, "", "offline", 0, 0, false, 0, false, "", store.DevicePeriodUsage{}, false))
	}

	sort.Slice(out, func(i, j int) bool {
		iOn := out[i].Status == "active" || out[i].Status == "static"
		jOn := out[j].Status == "active" || out[j].Status == "static"
		if iOn != jOn {
			return iOn
		}
		if iOn {
			ib := out[i].Usage.WanRxBytes + out[i].Usage.LanRxBytes
			jb := out[j].Usage.WanRxBytes + out[j].Usage.LanRxBytes
			if ib != jb {
				return ib > jb
			}
		} else if out[i].LastSeenUnix != out[j].LastSeenUnix {
			return out[i].LastSeenUnix > out[j].LastSeenUnix
		}
		if out[i].IPAddr != out[j].IPAddr {
			return out[i].IPAddr < out[j].IPAddr
		}
		return out[i].MACAddr < out[j].MACAddr
	})
	return out
}

// Get returns full details (including protocols and peers) for one device IP.
func (s *Service) Get(ip string, fromUnix, toUnix int64) (View, bool) {
	nowTime := time.Now()
	now := nowTime.Unix()
	sn := s.captureSnapshot(nowTime)

	var usage store.DevicePeriodUsage
	if s.store != nil {
		usage, _ = s.store.GetDeviceDetailUsage(ip, fromUnix, toUnix)
	}

	for _, d := range sn.rawDevices {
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
		rawHost := ""
		if pd, ok := sn.persByMAC[lMAC]; ok {
			firstSeen = pd.FirstSeen.Unix()
			lastSeen = pd.LastSeen.Unix()
			rawHost = pd.Hostname
		}
		return sn.build(d.IPAddr, lMAC, rawHost, d.Device, status, firstSeen, lastSeen, true, d.Flag, d.IsValid, d.Device, usage, true), true
	}

	for _, pd := range sn.persisted {
		if pd.IPAddr == ip {
			return sn.build(pd.IPAddr, strings.ToLower(pd.HWAddr), pd.Hostname, pd.Device, "offline", pd.FirstSeen.Unix(), pd.LastSeen.Unix(), false, 0, false, "", usage, true), true
		}
	}

	for _, cd := range sn.cfgDevices {
		if cd.IP == ip {
			return sn.build(cd.IP, strings.ToLower(cd.MAC), cd.Name, "", "offline", 0, 0, false, 0, false, "", usage, true), true
		}
	}

	return View{}, false
}

// LookupMAC finds a MAC address and interface for an IP across ARP, DHCP, and history.
func (s *Service) LookupMAC(ip string) (mac, iface string) {
	if s.neigh != nil {
		for _, dev := range s.neigh.GetDevices() {
			if dev.IPAddr == ip && dev.HWAddr != "" && dev.HWAddr != "00:00:00:00:00:00" {
				return dev.HWAddr, dev.Device
			}
		}
	}
	if s.dhcp != nil {
		if byIP, _, err := s.dhcp.GetLeasesMap(); err == nil {
			if l, ok := byIP[ip]; ok && l.MACAddr != "" {
				return l.MACAddr, ""
			}
		}
	}
	if s.store != nil {
		if persisted, err := s.store.GetPersistedDevices(); err == nil {
			for _, pd := range persisted {
				if pd.IPAddr == ip && pd.HWAddr != "" && pd.HWAddr != "00:00:00:00:00:00" {
					return pd.HWAddr, pd.Device
				}
			}
		}
	}
	return "", ""
}

// LookupInterfaceForMAC returns the last known interface for a MAC address.
func (s *Service) LookupInterfaceForMAC(mac string) string {
	if s.neigh != nil {
		for _, dev := range s.neigh.GetDevices() {
			if strings.EqualFold(dev.HWAddr, mac) && dev.Device != "" {
				return dev.Device
			}
		}
	}
	return ""
}

// CountUnknownOnline returns the count of active ARP devices missing from devices.yaml.
func (s *Service) CountUnknownOnline() int32 {
	if s.neigh == nil || s.policy == nil {
		return 0
	}
	cfgDevs := s.policy.GetDevices()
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
	var count int32
	for _, d := range s.neigh.GetDevices() {
		if !d.IsValid {
			continue
		}
		mac := strings.ToLower(d.HWAddr)
		if mac != "" && seen[mac] {
			continue
		}
		if mac != "" {
			seen[mac] = true
		}
		if !cfgMACs[mac] && !cfgIPs[d.IPAddr] {
			count++
		}
	}
	return count
}

// HostnameMap returns a map of IP -> display hostname for conntrack/top-talkers enrichment.
func (s *Service) HostnameMap() map[string]string {
	out := make(map[string]string)
	if s.store != nil {
		if persisted, err := s.store.GetPersistedDevices(); err == nil {
			for _, pd := range persisted {
				if pd.IPAddr != "" && pd.Hostname != "" {
					out[pd.IPAddr] = pd.Hostname
				}
			}
		}
	}
	if s.dhcp != nil {
		if byIP, _, err := s.dhcp.GetLeasesMap(); err == nil {
			for ip, l := range byIP {
				if l.Hostname != "" {
					out[ip] = l.Hostname
				}
			}
		}
	}
	if s.policy != nil {
		for _, cd := range s.policy.GetDevices() {
			if cd.IP != "" && cd.Name != "" {
				out[cd.IP] = cd.Name
			}
		}
	}
	return out
}
