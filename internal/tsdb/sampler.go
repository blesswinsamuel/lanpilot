package tsdb

import (
	"context"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/blesswinsamuel/lanpilot/internal/lanpilot"
)

// Narrow provider interfaces decouple Sampler from concrete collector implementations.
type FlowProvider interface {
	GetFlowStats() []lanpilot.FlowStat
}

type DeviceProvider interface {
	GetDevices() []lanpilot.ArpDeviceEntry
}

type HealthProvider interface {
	GetOverallHealth() lanpilot.OverallHealth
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

type trafficStats struct {
	dlBytes   uint64
	ulBytes   uint64
	dlPackets uint64
	ulPackets uint64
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

type devByteCounts struct {
	wanDl uint64
	wanUl uint64
	lanDl uint64
	lanUl uint64
}

type devPacketCounts struct {
	wanDl uint64
	wanUl uint64
	lanDl uint64
	lanUl uint64
}

type Sampler struct {
	db              *DB
	flowProvider    FlowProvider
	deviceProvider  DeviceProvider
	healthProvider  HealthProvider
	interval        time.Duration

	sampleMu sync.Mutex // serializes SampleOnce calls
	wg       sync.WaitGroup

	mu          sync.RWMutex
	liveRates   LiveRates
	deviceRates map[string]DeviceRate

	prevIngressBytes   uint64
	prevEgressBytes    uint64
	prevWanDlBytes     uint64
	prevWanUlBytes     uint64
	prevLanDlBytes     uint64
	prevLanUlBytes     uint64
	prevIngressPackets uint64
	prevEgressPackets  uint64
	prevWanDlPackets   uint64
	prevWanUlPackets   uint64
	prevLanDlPackets   uint64
	prevLanUlPackets   uint64
	prevTime           time.Time

	prevDeviceBytes   map[string]devByteCounts
	prevDevicePackets map[string]devPacketCounts
	prevDeviceProto   map[string]map[string]trafficStats
	prevDevicePeers   map[string]map[string]trafficStats

	lastDeviceUpsert time.Time
	knownDeviceState map[string]string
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

func NewSampler(
	db *DB,
	flows FlowProvider,
	devices DeviceProvider,
	health HealthProvider,
	interval time.Duration,
) *Sampler {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	if db != nil {
		db.SetSampleInterval(interval)
	}
	return &Sampler{
		db:                db,
		flowProvider:      flows,
		deviceProvider:    devices,
		healthProvider:    health,
		interval:          interval,
		deviceRates:       make(map[string]DeviceRate),
		prevDeviceBytes:   make(map[string]devByteCounts),
		prevDevicePackets: make(map[string]devPacketCounts),
		prevDeviceProto:   make(map[string]map[string]trafficStats),
		prevDevicePeers:   make(map[string]map[string]trafficStats),
		knownDeviceState:  make(map[string]string),
	}
}

func (s *Sampler) GetLiveRates() LiveRates {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.liveRates
}

func (s *Sampler) GetDeviceRates() map[string]DeviceRate {
	s.mu.RLock()
	defer s.mu.RUnlock()
	res := make(map[string]DeviceRate, len(s.deviceRates))
	for k, v := range s.deviceRates {
		cp := v
		if v.Protocols != nil {
			cp.Protocols = slices.Clone(v.Protocols)
		}
		if v.Peers != nil {
			cp.Peers = slices.Clone(v.Peers)
		}
		res[k] = cp
	}
	return res
}

func (s *Sampler) SampleOnce() {
	s.sampleMu.Lock()
	defer s.sampleMu.Unlock()

	now := time.Now()
	var samples []Sample

	// 1. Gather Traffic Stats
	var flows []lanpilot.FlowStat
	if s.flowProvider != nil {
		flows = s.flowProvider.GetFlowStats()
	}

	var curWanDlBytes, curWanUlBytes uint64
	var curLanDlBytes, curLanUlBytes uint64
	var curWanDlPackets, curWanUlPackets uint64
	var curLanDlPackets, curLanUlPackets uint64
	curDeviceBytes := make(map[string]devByteCounts)
	curDevicePackets := make(map[string]devPacketCounts)
	curDeviceProto := make(map[string]map[string]trafficStats)
	curDevicePeers := make(map[string]map[string]trafficStats)

	addProto := func(ip, proto string, dlB, ulB, dlP, ulP uint64) {
		if isExternalEndpoint(ip) {
			return
		}
		m, ok := curDeviceProto[ip]
		if !ok {
			m = make(map[string]trafficStats)
			curDeviceProto[ip] = m
		}
		st := m[proto]
		st.dlBytes += dlB
		st.ulBytes += ulB
		st.dlPackets += dlP
		st.ulPackets += ulP
		m[proto] = st
	}

	addPeer := func(ip, peerIP string, sentB, rcvdB, sentP, rcvdP uint64) {
		if isExternalEndpoint(ip) || isExternalEndpoint(peerIP) || ip == peerIP {
			return
		}
		m, ok := curDevicePeers[ip]
		if !ok {
			m = make(map[string]trafficStats)
			curDevicePeers[ip] = m
		}
		st := m[peerIP]
		st.ulBytes += sentB
		st.dlBytes += rcvdB
		st.ulPackets += sentP
		st.dlPackets += rcvdP
		m[peerIP] = st
	}

	for _, f := range flows {
		proto := normalizeProtocol(f.IPProto)
		srcExt := isExternalEndpoint(f.SrcIP)
		dstExt := isExternalEndpoint(f.DstIP)

		if !srcExt && !dstExt {
			// LAN-to-LAN packets traverse both TC ingress and egress; count once on ingress
			// (or when Direction is unset in unit tests) to avoid double counting.
			if f.Direction == "egress" {
				continue
			}
			curLanDlBytes += f.Bytes
			curLanUlBytes += f.Bytes
			curLanDlPackets += f.Packets
			curLanUlPackets += f.Packets

			sDevB := curDeviceBytes[f.SrcIP]
			sDevB.lanUl += f.Bytes
			curDeviceBytes[f.SrcIP] = sDevB

			dDevB := curDeviceBytes[f.DstIP]
			dDevB.lanDl += f.Bytes
			curDeviceBytes[f.DstIP] = dDevB

			sDevP := curDevicePackets[f.SrcIP]
			sDevP.lanUl += f.Packets
			curDevicePackets[f.SrcIP] = sDevP

			dDevP := curDevicePackets[f.DstIP]
			dDevP.lanDl += f.Packets
			curDevicePackets[f.DstIP] = dDevP

			addProto(f.SrcIP, proto, 0, f.Bytes, 0, f.Packets)
			addProto(f.DstIP, proto, f.Bytes, 0, f.Packets, 0)
			addPeer(f.SrcIP, f.DstIP, f.Bytes, 0, f.Packets, 0)
			addPeer(f.DstIP, f.SrcIP, 0, f.Bytes, 0, f.Packets)
		} else if !srcExt && dstExt {
			curWanUlBytes += f.Bytes
			curWanUlPackets += f.Packets

			sDevB := curDeviceBytes[f.SrcIP]
			sDevB.wanUl += f.Bytes
			curDeviceBytes[f.SrcIP] = sDevB

			sDevP := curDevicePackets[f.SrcIP]
			sDevP.wanUl += f.Packets
			curDevicePackets[f.SrcIP] = sDevP

			addProto(f.SrcIP, proto, 0, f.Bytes, 0, f.Packets)
		} else if srcExt && !dstExt {
			curWanDlBytes += f.Bytes
			curWanDlPackets += f.Packets

			dDevB := curDeviceBytes[f.DstIP]
			dDevB.wanDl += f.Bytes
			curDeviceBytes[f.DstIP] = dDevB

			dDevP := curDevicePackets[f.DstIP]
			dDevP.wanDl += f.Packets
			curDevicePackets[f.DstIP] = dDevP

			addProto(f.DstIP, proto, f.Bytes, 0, f.Packets, 0)
		}
	}

	curIngressBytes := curWanDlBytes + curLanDlBytes
	curEgressBytes := curWanUlBytes + curLanUlBytes
	curIngressPackets := curWanDlPackets + curLanDlPackets
	curEgressPackets := curWanUlPackets + curLanUlPackets

	var dlBytesRate, ulBytesRate, dlPktsRate, ulPktsRate float64
	var wanDlRate, wanUlRate, lanDlRate, lanUlRate float64
	var wanDlPktsRate, wanUlPktsRate, lanDlPktsRate, lanUlPktsRate float64
	var devSamples []Sample
	hasDelta := !s.prevTime.IsZero() && now.Sub(s.prevTime) > 0

	if hasDelta {
		dt := now.Sub(s.prevTime).Seconds()
		rate := func(cur, prev uint64) float64 {
			if cur >= prev {
				return float64(cur-prev) / dt
			}
			return 0
		}

		wanDlRate = rate(curWanDlBytes, s.prevWanDlBytes)
		wanUlRate = rate(curWanUlBytes, s.prevWanUlBytes)
		lanDlRate = rate(curLanDlBytes, s.prevLanDlBytes)
		lanUlRate = rate(curLanUlBytes, s.prevLanUlBytes)
		dlBytesRate = wanDlRate + lanDlRate
		ulBytesRate = wanUlRate + lanUlRate

		dlPktsRate = rate(curIngressPackets, s.prevIngressPackets)
		ulPktsRate = rate(curEgressPackets, s.prevEgressPackets)
		wanDlPktsRate = rate(curWanDlPackets, s.prevWanDlPackets)
		wanUlPktsRate = rate(curWanUlPackets, s.prevWanUlPackets)
		lanDlPktsRate = rate(curLanDlPackets, s.prevLanDlPackets)
		lanUlPktsRate = rate(curLanUlPackets, s.prevLanUlPackets)

		curDevRates := make(map[string]DeviceRate)
		allIPs := make(map[string]struct{}, len(curDeviceBytes)+len(s.prevDeviceBytes))
		for ip := range curDeviceBytes {
			allIPs[ip] = struct{}{}
		}
		for ip := range s.prevDeviceBytes {
			allIPs[ip] = struct{}{}
		}

		s.mu.RLock()
		prevDeviceRates := s.deviceRates
		s.mu.RUnlock()

		for ip := range allIPs {
			curB := curDeviceBytes[ip]
			prevB := s.prevDeviceBytes[ip]
			dWanDl := rate(curB.wanDl, prevB.wanDl)
			dWanUl := rate(curB.wanUl, prevB.wanUl)
			dLanDl := rate(curB.lanDl, prevB.lanDl)
			dLanUl := rate(curB.lanUl, prevB.lanUl)

			curP := curDevicePackets[ip]
			prevP := s.prevDevicePackets[ip]
			dWanDlP := rate(curP.wanDl, prevP.wanDl)
			dWanUlP := rate(curP.wanUl, prevP.wanUl)
			dLanDlP := rate(curP.lanDl, prevP.lanDl)
			dLanUlP := rate(curP.lanUl, prevP.lanUl)

			devDlRate := dWanDl + dLanDl
			devUlRate := dWanUl + dLanUl
			devDlPktsRate := dWanDlP + dLanDlP
			devUlPktsRate := dWanUlP + dLanUlP

			curProtMap := curDeviceProto[ip]
			prevProtMap := s.prevDeviceProto[ip]
			var protoStatsList []ProtocolStats
			for pName, curProt := range curProtMap {
				prevProt := prevProtMap[pName]
				protoStatsList = append(protoStatsList, ProtocolStats{
					Protocol:              pName,
					DownloadBytes:         curProt.dlBytes,
					UploadBytes:           curProt.ulBytes,
					DownloadPackets:       curProt.dlPackets,
					UploadPackets:         curProt.ulPackets,
					DownloadBytesPerSec:   rate(curProt.dlBytes, prevProt.dlBytes),
					UploadBytesPerSec:     rate(curProt.ulBytes, prevProt.ulBytes),
					DownloadPacketsPerSec: rate(curProt.dlPackets, prevProt.dlPackets),
					UploadPacketsPerSec:   rate(curProt.ulPackets, prevProt.ulPackets),
				})
			}
			sort.Slice(protoStatsList, func(a, b int) bool {
				return (protoStatsList[a].DownloadBytes + protoStatsList[a].UploadBytes) > (protoStatsList[b].DownloadBytes + protoStatsList[b].UploadBytes)
			})

			curPeerMap := curDevicePeers[ip]
			prevPeerMap := s.prevDevicePeers[ip]
			var peerStatsList []PeerTrafficStat
			for peerIP, curPeer := range curPeerMap {
				prevPeer := prevPeerMap[peerIP]
				peerStatsList = append(peerStatsList, PeerTrafficStat{
					IPAddr:                peerIP,
					BytesSent:             curPeer.ulBytes,
					BytesReceived:         curPeer.dlBytes,
					PacketsSent:           curPeer.ulPackets,
					PacketsReceived:       curPeer.dlPackets,
					UploadBytesPerSec:     rate(curPeer.ulBytes, prevPeer.ulBytes),
					DownloadBytesPerSec:   rate(curPeer.dlBytes, prevPeer.dlBytes),
					UploadPacketsPerSec:   rate(curPeer.ulPackets, prevPeer.ulPackets),
					DownloadPacketsPerSec: rate(curPeer.dlPackets, prevPeer.dlPackets),
				})
			}
			sort.Slice(peerStatsList, func(a, b int) bool {
				return (peerStatsList[a].BytesSent + peerStatsList[a].BytesReceived) > (peerStatsList[b].BytesSent + peerStatsList[b].BytesReceived)
			})

			prevRate := prevDeviceRates[ip]
			if devDlRate > 0 || devUlRate > 0 || devDlPktsRate > 0 || devUlPktsRate > 0 ||
				prevRate.DownloadBytesPerSec > 0 || prevRate.UploadBytesPerSec > 0 ||
				len(protoStatsList) > 0 || len(peerStatsList) > 0 {
				curDevRates[ip] = DeviceRate{
					DownloadBytesPerSec:      devDlRate,
					UploadBytesPerSec:        devUlRate,
					WanDownloadBytesPerSec:   dWanDl,
					WanUploadBytesPerSec:     dWanUl,
					LanDownloadBytesPerSec:   dLanDl,
					LanUploadBytesPerSec:     dLanUl,
					DownloadPacketsPerSec:    devDlPktsRate,
					UploadPacketsPerSec:      devUlPktsRate,
					WanDownloadPacketsPerSec: dWanDlP,
					WanUploadPacketsPerSec:   dWanUlP,
					LanDownloadPacketsPerSec: dLanDlP,
					LanUploadPacketsPerSec:   dLanUlP,
					Protocols:                protoStatsList,
					Peers:                    peerStatsList,
				}
				if devDlRate > 0 || prevRate.DownloadBytesPerSec > 0 {
					devSamples = append(devSamples, Sample{Metric: MetricDeviceTrafficBytesRate, Labels: map[string]string{"ip": ip, "direction": "ingress"}, Timestamp: now, Value: devDlRate})
				}
				if devUlRate > 0 || prevRate.UploadBytesPerSec > 0 {
					devSamples = append(devSamples, Sample{Metric: MetricDeviceTrafficBytesRate, Labels: map[string]string{"ip": ip, "direction": "egress"}, Timestamp: now, Value: devUlRate})
				}
				if dWanDl > 0 || prevRate.WanDownloadBytesPerSec > 0 {
					devSamples = append(devSamples, Sample{Metric: MetricDeviceWanBytesRate, Labels: map[string]string{"ip": ip, "direction": "ingress"}, Timestamp: now, Value: dWanDl})
				}
				if dWanUl > 0 || prevRate.WanUploadBytesPerSec > 0 {
					devSamples = append(devSamples, Sample{Metric: MetricDeviceWanBytesRate, Labels: map[string]string{"ip": ip, "direction": "egress"}, Timestamp: now, Value: dWanUl})
				}
				if dLanDl > 0 || prevRate.LanDownloadBytesPerSec > 0 {
					devSamples = append(devSamples, Sample{Metric: MetricDeviceLanBytesRate, Labels: map[string]string{"ip": ip, "direction": "ingress"}, Timestamp: now, Value: dLanDl})
				}
				if dLanUl > 0 || prevRate.LanUploadBytesPerSec > 0 {
					devSamples = append(devSamples, Sample{Metric: MetricDeviceLanBytesRate, Labels: map[string]string{"ip": ip, "direction": "egress"}, Timestamp: now, Value: dLanUl})
				}
				for _, proto := range protoStatsList {
					if proto.DownloadBytesPerSec > 0 {
						devSamples = append(devSamples, Sample{Metric: MetricDeviceProtocolBytesRate, Labels: map[string]string{"ip": ip, "protocol": proto.Protocol, "direction": "ingress"}, Timestamp: now, Value: proto.DownloadBytesPerSec})
					}
					if proto.UploadBytesPerSec > 0 {
						devSamples = append(devSamples, Sample{Metric: MetricDeviceProtocolBytesRate, Labels: map[string]string{"ip": ip, "protocol": proto.Protocol, "direction": "egress"}, Timestamp: now, Value: proto.UploadBytesPerSec})
					}
				}
				for _, peer := range peerStatsList {
					if peer.DownloadBytesPerSec > 0 {
						devSamples = append(devSamples, Sample{Metric: MetricDevicePeerBytesRate, Labels: map[string]string{"ip": ip, "peer_ip": peer.IPAddr, "direction": "ingress"}, Timestamp: now, Value: peer.DownloadBytesPerSec})
					}
					if peer.UploadBytesPerSec > 0 {
						devSamples = append(devSamples, Sample{Metric: MetricDevicePeerBytesRate, Labels: map[string]string{"ip": ip, "peer_ip": peer.IPAddr, "direction": "egress"}, Timestamp: now, Value: peer.UploadBytesPerSec})
					}
				}
			}
		}

		s.mu.Lock()
		s.deviceRates = curDevRates
		s.mu.Unlock()
	}

	s.prevDeviceBytes = curDeviceBytes
	s.prevDevicePackets = curDevicePackets
	s.prevDeviceProto = curDeviceProto
	s.prevDevicePeers = curDevicePeers
	s.prevWanDlBytes = curWanDlBytes
	s.prevWanUlBytes = curWanUlBytes
	s.prevLanDlBytes = curLanDlBytes
	s.prevLanUlBytes = curLanUlBytes
	s.prevIngressBytes = curIngressBytes
	s.prevEgressBytes = curEgressBytes
	s.prevWanDlPackets = curWanDlPackets
	s.prevWanUlPackets = curWanUlPackets
	s.prevLanDlPackets = curLanDlPackets
	s.prevLanUlPackets = curLanUlPackets
	s.prevIngressPackets = curIngressPackets
	s.prevEgressPackets = curEgressPackets
	s.prevTime = now

	// Skip emitting artificial all-zero router samples on the very first baseline tick.
	if hasDelta {
		samples = append(samples,
			Sample{Metric: MetricTrafficBytesRate, Labels: map[string]string{"direction": "ingress"}, Timestamp: now, Value: dlBytesRate},
			Sample{Metric: MetricTrafficBytesRate, Labels: map[string]string{"direction": "egress"}, Timestamp: now, Value: ulBytesRate},
			Sample{Metric: MetricTrafficPacketsRate, Labels: map[string]string{"direction": "ingress"}, Timestamp: now, Value: dlPktsRate},
			Sample{Metric: MetricTrafficPacketsRate, Labels: map[string]string{"direction": "egress"}, Timestamp: now, Value: ulPktsRate},
			Sample{Metric: MetricWanTrafficBytesRate, Labels: map[string]string{"direction": "ingress"}, Timestamp: now, Value: wanDlRate},
			Sample{Metric: MetricWanTrafficBytesRate, Labels: map[string]string{"direction": "egress"}, Timestamp: now, Value: wanUlRate},
			Sample{Metric: MetricWanTrafficPacketsRate, Labels: map[string]string{"direction": "ingress"}, Timestamp: now, Value: wanDlPktsRate},
			Sample{Metric: MetricWanTrafficPacketsRate, Labels: map[string]string{"direction": "egress"}, Timestamp: now, Value: wanUlPktsRate},
			Sample{Metric: MetricLanTrafficBytesRate, Labels: map[string]string{"direction": "ingress"}, Timestamp: now, Value: lanDlRate},
			Sample{Metric: MetricLanTrafficBytesRate, Labels: map[string]string{"direction": "egress"}, Timestamp: now, Value: lanUlRate},
			Sample{Metric: MetricLanTrafficPacketsRate, Labels: map[string]string{"direction": "ingress"}, Timestamp: now, Value: lanDlPktsRate},
			Sample{Metric: MetricLanTrafficPacketsRate, Labels: map[string]string{"direction": "egress"}, Timestamp: now, Value: lanUlPktsRate},
		)
		samples = append(samples, devSamples...)
	}

	// 2. Gather Internet Check Stats
	var health lanpilot.OverallHealth
	if s.healthProvider != nil {
		health = s.healthProvider.GetOverallHealth()
	}

	// 3. Gather Devices & update knownDeviceState only after DB upsert succeeds.
	var devices []lanpilot.ArpDeviceEntry
	if s.deviceProvider != nil {
		devices = s.deviceProvider.GetDevices()
	}
	var validDevices int32
	var devicesToUpsert []PersistedDevice
	pendingState := make(map[string]string)
	activeMACs := make(map[string]bool, len(devices))
	needsPeriodicRefresh := now.Sub(s.lastDeviceUpsert) >= 5*time.Minute

	for _, d := range devices {
		if d.IsValid {
			validDevices++
		}
		mac := strings.ToLower(strings.TrimSpace(d.HWAddr))
		if mac != "" && mac != "00:00:00:00:00:00" && (d.Flag&2 != 0 || d.Flag&4 != 0) {
			activeMACs[mac] = true
			stateSig := d.IPAddr + "|" + d.Device
			if needsPeriodicRefresh || s.knownDeviceState[mac] != stateSig {
				pendingState[mac] = stateSig
				devicesToUpsert = append(devicesToUpsert, PersistedDevice{
					HWAddr:    mac,
					IPAddr:    d.IPAddr,
					Device:    d.Device,
					FirstSeen: now,
					LastSeen:  now,
				})
			}
		}
	}

	if s.db != nil && len(devicesToUpsert) > 0 {
		if err := s.db.UpsertDevices(devicesToUpsert); err != nil {
			log.Printf("error upserting devices to tsdb: %v", err)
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

	samples = append(samples,
		Sample{Metric: MetricConnectedDevicesCount, Labels: map[string]string{}, Timestamp: now, Value: float64(validDevices)},
	)

	s.mu.Lock()
	s.liveRates = LiveRates{
		DownloadBytesPerSec:      dlBytesRate,
		UploadBytesPerSec:        ulBytesRate,
		DownloadPacketsPerSec:    dlPktsRate,
		UploadPacketsPerSec:      ulPktsRate,
		TotalDownloadBytes:       curIngressBytes,
		TotalUploadBytes:         curEgressBytes,
		TotalDownloadPackets:     curIngressPackets,
		TotalUploadPackets:       curEgressPackets,
		InternetIsUp:             health.IsUp,
		InternetStatus:           health.Status,
		InternetLatencySeconds:   health.LatencySeconds,
		InternetPacketLossRatio:  health.PacketLossRatio,
		InternetJitterSeconds:    health.JitterSeconds,
		ConnectedDevicesCount:    validDevices,
		LastSampleTime:           now,
		WanDownloadBytesPerSec:   wanDlRate,
		WanUploadBytesPerSec:     wanUlRate,
		LanDownloadBytesPerSec:   lanDlRate,
		LanUploadBytesPerSec:     lanUlRate,
		WanDownloadPacketsPerSec: wanDlPktsRate,
		WanUploadPacketsPerSec:   wanUlPktsRate,
		LanDownloadPacketsPerSec: lanDlPktsRate,
		LanUploadPacketsPerSec:   lanUlPktsRate,
		TotalWanDownloadBytes:    curWanDlBytes,
		TotalWanUploadBytes:      curWanUlBytes,
		TotalLanDownloadBytes:    curLanDlBytes,
		TotalLanUploadBytes:      curLanUlBytes,
		TotalWanDownloadPackets:  curWanDlPackets,
		TotalWanUploadPackets:    curWanUlPackets,
		TotalLanDownloadPackets:  curLanDlPackets,
		TotalLanUploadPackets:    curLanUlPackets,
	}
	s.mu.Unlock()

	if s.db != nil && len(samples) > 0 {
		if err := s.db.InsertSamples(samples); err != nil {
			log.Printf("error inserting metric samples to tsdb: %v", err)
		}
	}
}

func (s *Sampler) Start(ctx context.Context) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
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
	}()
}

// Wait blocks until the background sampler goroutine has exited.
func (s *Sampler) Wait() {
	s.wg.Wait()
}
