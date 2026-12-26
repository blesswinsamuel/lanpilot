package sampler

import (
	"context"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/blesswinsamuel/lanpilot/internal/collector/ebpf"
	"github.com/blesswinsamuel/lanpilot/internal/collector/neigh"
	"github.com/blesswinsamuel/lanpilot/internal/events"
	"github.com/blesswinsamuel/lanpilot/internal/probe"
	"github.com/blesswinsamuel/lanpilot/internal/store"
)

const maxPeersPerDevice = 32

type FlowProvider interface {
	GetFlowStats() []ebpf.FlowStat
}

type DeviceProvider interface {
	GetDevices() []neigh.ArpDeviceEntry
}

type HealthProvider interface {
	GetOverallHealth() probe.OverallHealth
}

type LiveRates struct {
	DownloadBytesPerSec   float64
	UploadBytesPerSec     float64
	DownloadPacketsPerSec float64
	UploadPacketsPerSec   float64

	TotalDownloadBytes   uint64
	TotalUploadBytes     uint64
	TotalDownloadPackets uint64
	TotalUploadPackets   uint64

	WanDownloadBytesPerSec   float64
	WanUploadBytesPerSec     float64
	LanDownloadBytesPerSec   float64
	LanUploadBytesPerSec     float64
	WanDownloadPacketsPerSec float64
	WanUploadPacketsPerSec   float64
	LanDownloadPacketsPerSec float64
	LanUploadPacketsPerSec   float64

	TotalWanDownloadBytes   uint64
	TotalWanUploadBytes     uint64
	TotalLanDownloadBytes   uint64
	TotalLanUploadBytes     uint64
	TotalWanDownloadPackets uint64
	TotalWanUploadPackets   uint64
	TotalLanDownloadPackets uint64
	TotalLanUploadPackets   uint64

	InternetIsUp            bool
	InternetStatus          string
	InternetLatencySeconds  float64
	InternetPacketLossRatio float64
	InternetJitterSeconds   float64
	ConnectedDevicesCount   int32
	LastSampleTime          time.Time
}

type ProtocolStats struct {
	Protocol              string
	DownloadBytes         uint64
	UploadBytes           uint64
	DownloadPackets       uint64
	UploadPackets         uint64
	DownloadBytesPerSec   float64
	UploadBytesPerSec     float64
	DownloadPacketsPerSec float64
	UploadPacketsPerSec   float64
}

type PeerTrafficStat struct {
	IPAddr                string
	BytesSent             uint64
	BytesReceived         uint64
	PacketsSent           uint64
	PacketsReceived       uint64
	UploadBytesPerSec     float64
	DownloadBytesPerSec   float64
	UploadPacketsPerSec   float64
	DownloadPacketsPerSec float64
}

type DeviceRate struct {
	DownloadBytesPerSec      float64
	UploadBytesPerSec        float64
	WanDownloadBytesPerSec   float64
	WanUploadBytesPerSec     float64
	LanDownloadBytesPerSec   float64
	LanUploadBytesPerSec     float64
	DownloadPacketsPerSec    float64
	UploadPacketsPerSec      float64
	WanDownloadPacketsPerSec float64
	WanUploadPacketsPerSec   float64
	LanDownloadPacketsPerSec float64
	LanUploadPacketsPerSec   float64

	Protocols []ProtocolStats
	Peers     []PeerTrafficStat
}

type flowKey struct {
	direction string
	ethProto  string
	ipProto   string
	srcIP     string
	dstIP     string
}

type flowCounter struct {
	bytes   uint64
	packets uint64
}

type peerAccum struct {
	sentB   uint64
	rcvdB   uint64
	sentP   uint64
	rcvdP   uint64
	sentBps float64
	rcvdBps float64
	sentPps float64
	rcvdPps float64
}

type protoAccum struct {
	dlB   uint64
	ulB   uint64
	dlP   uint64
	ulP   uint64
	dlBps float64
	ulBps float64
	dlPps float64
	ulPps float64
}

// Sampler tracks per-flow deltas so eBPF LRU evictions never zero out a device's rate.
// It persists exact byte/packet deltas into store.Store and keeps bounded peer stats in memory.
type Sampler struct {
	store          *store.Store
	flowProvider   FlowProvider
	deviceProvider DeviceProvider
	healthProvider HealthProvider
	bus            *events.Bus
	interval       time.Duration

	isKnownDevice func(mac, ip string) bool

	sampleMu sync.Mutex

	mu          sync.RWMutex
	liveRates   LiveRates
	deviceRates map[string]DeviceRate
	peerTotals  map[string]map[string]*peerAccum

	prevFlows map[flowKey]flowCounter
	prevTime  time.Time

	cumWanRxB, cumWanTxB, cumLanRxB, cumLanTxB uint64
	cumWanRxP, cumWanTxP, cumLanRxP, cumLanTxP uint64

	lastDeviceUpsert time.Time
	knownDeviceState map[string]string
	seenKnownMACs    map[string]bool
	initializedDevs  bool
}

func New(
	st *store.Store,
	flows FlowProvider,
	devices DeviceProvider,
	health HealthProvider,
	bus *events.Bus,
	interval time.Duration,
) *Sampler {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	return &Sampler{
		store:            st,
		flowProvider:     flows,
		deviceProvider:   devices,
		healthProvider:   health,
		bus:              bus,
		interval:         interval,
		deviceRates:      make(map[string]DeviceRate),
		peerTotals:       make(map[string]map[string]*peerAccum),
		prevFlows:        make(map[flowKey]flowCounter),
		knownDeviceState: make(map[string]string),
		seenKnownMACs:    make(map[string]bool),
	}
}

// SetKnownDeviceChecker registers a callback used to identify unconfigured devices
// when emitting device_joined events.
func (s *Sampler) SetKnownDeviceChecker(fn func(mac, ip string) bool) {
	s.sampleMu.Lock()
	s.isKnownDevice = fn
	s.sampleMu.Unlock()
}

func normalizeProtocol(proto string) string {
	p := strings.ToUpper(strings.TrimSpace(proto))
	switch {
	case strings.Contains(p, "TCP"):
		return "TCP"
	case strings.Contains(p, "UDP"):
		return "UDP"
	case strings.Contains(p, "ICMP"):
		return "ICMP"
	case strings.Contains(p, "IGMP"):
		return "IGMP"
	case strings.Contains(p, "ESP"):
		return "ESP"
	case strings.Contains(p, "GRE"):
		return "GRE"
	default:
		if p == "" || p == "UNKNOWN" {
			return "OTHER"
		}
		return p
	}
}

func isExternalEndpoint(ip string) bool {
	return ip == "" || ip == "internet" || ip == "ipv6"
}

func (s *Sampler) GetLiveRates() LiveRates {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.liveRates
}

func (s *Sampler) GetDeviceRates() map[string]DeviceRate {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]DeviceRate, len(s.deviceRates))
	for k, v := range s.deviceRates {
		cp := v
		if v.Protocols != nil {
			cp.Protocols = slices.Clone(v.Protocols)
		}
		if v.Peers != nil {
			cp.Peers = slices.Clone(v.Peers)
		}
		out[k] = cp
	}
	return out
}

func (s *Sampler) SampleOnce() {
	s.sampleMu.Lock()
	defer s.sampleMu.Unlock()

	now := time.Now()
	hasPrev := !s.prevTime.IsZero() && now.Sub(s.prevTime) > 0
	dt := now.Sub(s.prevTime).Seconds()

	var flows []ebpf.FlowStat
	if s.flowProvider != nil {
		flows = s.flowProvider.GetFlowStats()
	}

	nextFlows := make(map[flowKey]flowCounter, len(flows))
	var dWanRxB, dWanTxB, dLanRxB, dLanTxB uint64
	var dWanRxP, dWanTxP, dLanRxP, dLanTxP uint64

	type devDelta struct {
		wanRxB, wanTxB, lanRxB, lanTxB uint64
		wanRxP, wanTxP, lanRxP, lanTxP uint64
	}
	devDeltas := make(map[string]*devDelta)
	protoDeltas := make(map[string]map[string]*protoAccum)
	peerDeltas := make(map[string]map[string]*peerAccum)

	getDev := func(ip string) *devDelta {
		d, ok := devDeltas[ip]
		if !ok {
			d = &devDelta{}
			devDeltas[ip] = d
		}
		return d
	}
	addProto := func(ip, proto string, dlB, ulB, dlP, ulP uint64) {
		if isExternalEndpoint(ip) {
			return
		}
		m, ok := protoDeltas[ip]
		if !ok {
			m = make(map[string]*protoAccum)
			protoDeltas[ip] = m
		}
		pa, ok := m[proto]
		if !ok {
			pa = &protoAccum{}
			m[proto] = pa
		}
		pa.dlB += dlB
		pa.ulB += ulB
		pa.dlP += dlP
		pa.ulP += ulP
	}
	addPeer := func(ip, peerIP string, sentB, rcvdB, sentP, rcvdP uint64) {
		if isExternalEndpoint(ip) || isExternalEndpoint(peerIP) || ip == peerIP {
			return
		}
		m, ok := peerDeltas[ip]
		if !ok {
			m = make(map[string]*peerAccum)
			peerDeltas[ip] = m
		}
		pa, ok := m[peerIP]
		if !ok {
			pa = &peerAccum{}
			m[peerIP] = pa
		}
		pa.sentB += sentB
		pa.rcvdB += rcvdB
		pa.sentP += sentP
		pa.rcvdP += rcvdP
	}

	// Compute per-flow delta independently: if a flow is evicted from eBPF's LRU map,
	// it simply disappears from nextFlows without lowering any other flow's counter.
	for _, f := range flows {
		key := flowKey{
			direction: f.Direction,
			ethProto:  f.EthProto,
			ipProto:   f.IPProto,
			srcIP:     f.SrcIP,
			dstIP:     f.DstIP,
		}
		nextFlows[key] = flowCounter{bytes: f.Bytes, packets: f.Packets}
		if !hasPrev {
			continue
		}

		prev, existed := s.prevFlows[key]
		var db, dp uint64
		if existed && f.Bytes >= prev.bytes {
			db = f.Bytes - prev.bytes
			if f.Packets >= prev.packets {
				dp = f.Packets - prev.packets
			}
		} else if !existed {
			// New flow since last tick: count its accumulated bytes/packets.
			db = f.Bytes
			dp = f.Packets
		}
		if db == 0 && dp == 0 {
			continue
		}

		proto := normalizeProtocol(f.IPProto)
		srcExt := isExternalEndpoint(f.SrcIP)
		dstExt := isExternalEndpoint(f.DstIP)

		if !srcExt && !dstExt {
			// LAN-to-LAN packets traverse both TC ingress and egress; count once on ingress.
			if f.Direction == "egress" {
				continue
			}
			dLanRxB += db
			dLanTxB += db
			dLanRxP += dp
			dLanTxP += dp

			sd := getDev(f.SrcIP)
			sd.lanTxB += db
			sd.lanTxP += dp
			dd := getDev(f.DstIP)
			dd.lanRxB += db
			dd.lanRxP += dp

			addProto(f.SrcIP, proto, 0, db, 0, dp)
			addProto(f.DstIP, proto, db, 0, dp, 0)
			addPeer(f.SrcIP, f.DstIP, db, 0, dp, 0)
			addPeer(f.DstIP, f.SrcIP, 0, db, 0, dp)
		} else if !srcExt && dstExt {
			dWanTxB += db
			dWanTxP += dp
			sd := getDev(f.SrcIP)
			sd.wanTxB += db
			sd.wanTxP += dp
			addProto(f.SrcIP, proto, 0, db, 0, dp)
		} else if srcExt && !dstExt {
			dWanRxB += db
			dWanRxP += dp
			dd := getDev(f.DstIP)
			dd.wanRxB += db
			dd.wanRxP += dp
			addProto(f.DstIP, proto, db, 0, dp, 0)
		}
	}

	s.prevFlows = nextFlows
	s.prevTime = now

	var health probe.OverallHealth
	if s.healthProvider != nil {
		health = s.healthProvider.GetOverallHealth()
	}

	var devices []neigh.ArpDeviceEntry
	if s.deviceProvider != nil {
		devices = s.deviceProvider.GetDevices()
	}
	var validDevices int32
	var devicesToUpsert []store.PersistedDevice
	pendingState := make(map[string]string)
	activeMACs := make(map[string]bool, len(devices))
	needsPeriodicRefresh := now.Sub(s.lastDeviceUpsert) >= 5*time.Minute

	if !s.initializedDevs && s.store != nil {
		if existing, err := s.store.GetPersistedDevices(); err == nil {
			for _, pd := range existing {
				s.seenKnownMACs[strings.ToLower(pd.HWAddr)] = true
			}
		}
		s.initializedDevs = true
	}

	for _, d := range devices {
		if d.IsValid {
			validDevices++
		}
		mac := strings.ToLower(strings.TrimSpace(d.HWAddr))
		if mac == "" || mac == "00:00:00:00:00:00" || (d.Flag&2 == 0 && d.Flag&4 == 0) {
			continue
		}
		activeMACs[mac] = true
		stateSig := d.IPAddr + "|" + d.Device
		if needsPeriodicRefresh || s.knownDeviceState[mac] != stateSig {
			pendingState[mac] = stateSig
			devicesToUpsert = append(devicesToUpsert, store.PersistedDevice{
				HWAddr:    mac,
				IPAddr:    d.IPAddr,
				Device:    d.Device,
				FirstSeen: now,
				LastSeen:  now,
			})
		}
		// Emit event for newly discovered unconfigured device.
		if !s.seenKnownMACs[mac] {
			s.seenKnownMACs[mac] = true
			configured := s.isKnownDevice != nil && s.isKnownDevice(mac, d.IPAddr)
			if !configured && s.bus != nil {
				s.bus.Publish(events.Event{
					Timestamp: now,
					Kind:      events.KindDeviceJoined,
					Severity:  events.SeverityInfo,
					Title:     "New device joined LAN",
					Message:   "Observed " + d.IPAddr + " (" + mac + ") on " + d.Device,
					Target:    d.IPAddr,
				})
			}
		}
	}

	if s.store != nil && len(devicesToUpsert) > 0 {
		if err := s.store.UpsertDevices(devicesToUpsert); err != nil {
			slog.Warn("upsert devices failed", "err", err)
		} else {
			for mac, sig := range pendingState {
				s.knownDeviceState[mac] = sig
			}
			for mac := range s.knownDeviceState {
				if !activeMACs[mac] {
					delete(s.knownDeviceState, mac)
				}
			}
			s.lastDeviceUpsert = now
		}
	}

	if !hasPrev {
		s.mu.Lock()
		s.liveRates.ConnectedDevicesCount = validDevices
		s.liveRates.InternetIsUp = health.IsUp
		s.liveRates.InternetStatus = health.Status
		s.liveRates.InternetLatencySeconds = health.LatencySeconds
		s.liveRates.InternetPacketLossRatio = health.PacketLossRatio
		s.liveRates.InternetJitterSeconds = health.JitterSeconds
		s.liveRates.LastSampleTime = now
		s.mu.Unlock()
		return
	}

	s.cumWanRxB += dWanRxB
	s.cumWanTxB += dWanTxB
	s.cumLanRxB += dLanRxB
	s.cumLanTxB += dLanTxB
	s.cumWanRxP += dWanRxP
	s.cumWanTxP += dWanTxP
	s.cumLanRxP += dLanRxP
	s.cumLanTxP += dLanTxP

	// Build per-device rates & bounded in-memory peer matrix.
	curDevRates := make(map[string]DeviceRate, len(devDeltas))
	batch := store.TrafficBatch{
		Timestamp:     now,
		ActiveDevices: int(validDevices),
		Router: store.TrafficCounters{
			WanRxBytes:   dWanRxB,
			WanTxBytes:   dWanTxB,
			LanRxBytes:   dLanRxB,
			LanTxBytes:   dLanTxB,
			WanRxPackets: dWanRxP,
			WanTxPackets: dWanTxP,
			LanRxPackets: dLanRxP,
			LanTxPackets: dLanTxP,
		},
		Devices: make([]store.DeviceTrafficDelta, 0, len(devDeltas)),
	}

	for ip, dd := range devDeltas {
		batch.Devices = append(batch.Devices, store.DeviceTrafficDelta{
			IP:         ip,
			WanRxBytes: dd.wanRxB,
			WanTxBytes: dd.wanTxB,
			LanRxBytes: dd.lanRxB,
			LanTxBytes: dd.lanTxB,
		})

		var protos []ProtocolStats
		if pm := protoDeltas[ip]; pm != nil {
			protos = make([]ProtocolStats, 0, len(pm))
			for pName, pa := range pm {
				batch.Protocols = append(batch.Protocols, store.DeviceProtoDelta{
					IP:       ip,
					Protocol: pName,
					RxBytes:  pa.dlB,
					TxBytes:  pa.ulB,
				})
				protos = append(protos, ProtocolStats{
					Protocol:              pName,
					DownloadBytes:         pa.dlB,
					UploadBytes:           pa.ulB,
					DownloadPackets:       pa.dlP,
					UploadPackets:         pa.ulP,
					DownloadBytesPerSec:   float64(pa.dlB) / dt,
					UploadBytesPerSec:     float64(pa.ulB) / dt,
					DownloadPacketsPerSec: float64(pa.dlP) / dt,
					UploadPacketsPerSec:   float64(pa.ulP) / dt,
				})
			}
			sort.Slice(protos, func(i, j int) bool {
				return (protos[i].DownloadBytes + protos[i].UploadBytes) > (protos[j].DownloadBytes + protos[j].UploadBytes)
			})
		}

		// Update bounded in-memory peers for this device.
		var peers []PeerTrafficStat
		if pm := peerDeltas[ip]; pm != nil {
			totMap, ok := s.peerTotals[ip]
			if !ok {
				totMap = make(map[string]*peerAccum)
				s.peerTotals[ip] = totMap
			}
			for peerIP, pa := range pm {
				acc, ok := totMap[peerIP]
				if !ok {
					acc = &peerAccum{}
					totMap[peerIP] = acc
				}
				acc.sentB += pa.sentB
				acc.rcvdB += pa.rcvdB
				acc.sentP += pa.sentP
				acc.rcvdP += pa.rcvdP
				acc.sentBps = float64(pa.sentB) / dt
				acc.rcvdBps = float64(pa.rcvdB) / dt
				acc.sentPps = float64(pa.sentP) / dt
				acc.rcvdPps = float64(pa.rcvdP) / dt
			}
			// Bound map size to prevent unbounded growth.
			if len(totMap) > maxPeersPerDevice*2 {
				type kv struct {
					ip    string
					total uint64
				}
				all := make([]kv, 0, len(totMap))
				for k, v := range totMap {
					all = append(all, kv{k, v.sentB + v.rcvdB})
				}
				sort.Slice(all, func(i, j int) bool { return all[i].total > all[j].total })
				for _, drop := range all[maxPeersPerDevice:] {
					delete(totMap, drop.ip)
				}
			}
			peers = make([]PeerTrafficStat, 0, min(len(totMap), maxPeersPerDevice))
			for peerIP, acc := range totMap {
				peers = append(peers, PeerTrafficStat{
					IPAddr:                peerIP,
					BytesSent:             acc.sentB,
					BytesReceived:         acc.rcvdB,
					PacketsSent:           acc.sentP,
					PacketsReceived:       acc.rcvdP,
					UploadBytesPerSec:     acc.sentBps,
					DownloadBytesPerSec:   acc.rcvdBps,
					UploadPacketsPerSec:   acc.sentPps,
					DownloadPacketsPerSec: acc.rcvdPps,
				})
			}
			sort.Slice(peers, func(i, j int) bool {
				return (peers[i].BytesSent + peers[i].BytesReceived) > (peers[j].BytesSent + peers[j].BytesReceived)
			})
			if len(peers) > maxPeersPerDevice {
				peers = peers[:maxPeersPerDevice]
			}
		}

		curDevRates[ip] = DeviceRate{
			DownloadBytesPerSec:      float64(dd.wanRxB+dd.lanRxB) / dt,
			UploadBytesPerSec:        float64(dd.wanTxB+dd.lanTxB) / dt,
			WanDownloadBytesPerSec:   float64(dd.wanRxB) / dt,
			WanUploadBytesPerSec:     float64(dd.wanTxB) / dt,
			LanDownloadBytesPerSec:   float64(dd.lanRxB) / dt,
			LanUploadBytesPerSec:     float64(dd.lanTxB) / dt,
			DownloadPacketsPerSec:    float64(dd.wanRxP+dd.lanRxP) / dt,
			UploadPacketsPerSec:      float64(dd.wanTxP+dd.lanTxP) / dt,
			WanDownloadPacketsPerSec: float64(dd.wanRxP) / dt,
			WanUploadPacketsPerSec:   float64(dd.wanTxP) / dt,
			LanDownloadPacketsPerSec: float64(dd.lanRxP) / dt,
			LanUploadPacketsPerSec:   float64(dd.lanTxP) / dt,
			Protocols:                protos,
			Peers:                    peers,
		}
	}

	s.mu.Lock()
	s.deviceRates = curDevRates
	s.liveRates = LiveRates{
		DownloadBytesPerSec:      float64(dWanRxB+dLanRxB) / dt,
		UploadBytesPerSec:        float64(dWanTxB+dLanTxB) / dt,
		DownloadPacketsPerSec:    float64(dWanRxP+dLanRxP) / dt,
		UploadPacketsPerSec:      float64(dWanTxP+dLanTxP) / dt,
		TotalDownloadBytes:       s.cumWanRxB + s.cumLanRxB,
		TotalUploadBytes:         s.cumWanTxB + s.cumLanTxB,
		TotalDownloadPackets:     s.cumWanRxP + s.cumLanRxP,
		TotalUploadPackets:       s.cumWanTxP + s.cumLanTxP,
		WanDownloadBytesPerSec:   float64(dWanRxB) / dt,
		WanUploadBytesPerSec:     float64(dWanTxB) / dt,
		LanDownloadBytesPerSec:   float64(dLanRxB) / dt,
		LanUploadBytesPerSec:     float64(dLanTxB) / dt,
		WanDownloadPacketsPerSec: float64(dWanRxP) / dt,
		WanUploadPacketsPerSec:   float64(dWanTxP) / dt,
		LanDownloadPacketsPerSec: float64(dLanRxP) / dt,
		LanUploadPacketsPerSec:   float64(dLanTxP) / dt,
		TotalWanDownloadBytes:    s.cumWanRxB,
		TotalWanUploadBytes:      s.cumWanTxB,
		TotalLanDownloadBytes:    s.cumLanRxB,
		TotalLanUploadBytes:      s.cumLanTxB,
		TotalWanDownloadPackets:  s.cumWanRxP,
		TotalWanUploadPackets:    s.cumWanTxP,
		TotalLanDownloadPackets:  s.cumLanRxP,
		TotalLanUploadPackets:    s.cumLanTxP,
		InternetIsUp:             health.IsUp,
		InternetStatus:           health.Status,
		InternetLatencySeconds:   health.LatencySeconds,
		InternetPacketLossRatio:  health.PacketLossRatio,
		InternetJitterSeconds:    health.JitterSeconds,
		ConnectedDevicesCount:    validDevices,
		LastSampleTime:           now,
	}
	s.mu.Unlock()

	if s.store != nil {
		if err := s.store.RecordTraffic(batch); err != nil {
			slog.Warn("record traffic batch failed", "err", err)
		}
	}
}

// Run executes the sampling loop until ctx is cancelled.
func (s *Sampler) Run(ctx context.Context) {
	s.SampleOnce()
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			s.SampleOnce()
		case <-ctx.Done():
			return
		}
	}
}
