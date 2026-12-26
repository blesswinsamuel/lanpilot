package probe

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type ProbeType string

const (
	ProbeICMP ProbeType = "icmp"
	ProbeDNS  ProbeType = "dns"
	ProbeHTTP ProbeType = "http"
	ProbeTCP  ProbeType = "tcp"
)

type TargetConfig struct {
	Name   string    `json:"name"`
	Target string    `json:"target"`
	Type   ProbeType `json:"type"`
}

type ProbeResult struct {
	Target          TargetConfig
	IsUp            bool
	Latency         time.Duration
	MinLatency      time.Duration
	MaxLatency      time.Duration
	AvgLatency      time.Duration
	Jitter          time.Duration
	PacketLossRatio float64
	LastError       string
	Timestamp       time.Time
}

// TargetState maintains the latest performance snapshot for a probe target.
type TargetState struct {
	Config TargetConfig

	mu              sync.RWMutex
	isUp            bool
	lastLatency     time.Duration
	minLatency      time.Duration
	maxLatency      time.Duration
	avgLatency      time.Duration
	jitter          time.Duration
	packetLossRatio float64
	lastError       string
	lastChecked     time.Time
}

func NewTargetState(cfg TargetConfig) *TargetState {
	return &TargetState{Config: cfg}
}

func (ts *TargetState) Update(res ProbeResult) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.isUp = res.IsUp
	ts.lastLatency = res.Latency
	ts.minLatency = res.MinLatency
	ts.maxLatency = res.MaxLatency
	ts.avgLatency = res.AvgLatency
	ts.jitter = res.Jitter
	ts.packetLossRatio = res.PacketLossRatio
	ts.lastError = res.LastError
	ts.lastChecked = res.Timestamp
}

func (ts *TargetState) Snapshot() ProbeResult {
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	return ProbeResult{
		Target:          ts.Config,
		IsUp:            ts.isUp,
		Latency:         ts.lastLatency,
		MinLatency:      ts.minLatency,
		MaxLatency:      ts.maxLatency,
		AvgLatency:      ts.avgLatency,
		Jitter:          ts.jitter,
		PacketLossRatio: ts.packetLossRatio,
		LastError:       ts.lastError,
		Timestamp:       ts.lastChecked,
	}
}

func computeICMPChecksum(data []byte) uint16 {
	var sum uint32
	for i := 0; i < len(data)-1; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(data[i : i+2]))
	}
	if len(data)%2 == 1 {
		sum += uint32(data[len(data)-1]) << 8
	}
	for (sum >> 16) > 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}

func stripIPv4Header(pkt []byte) []byte {
	if len(pkt) >= 20 && (pkt[0]>>4) == 4 {
		ihl := int(pkt[0]&0x0f) * 4
		if ihl >= 20 && len(pkt) >= ihl {
			return pkt[ihl:]
		}
	}
	return pkt
}

func summarizeRTTs(rtts []time.Duration) (minLat, avgLat, maxLat, jitter time.Duration) {
	n := len(rtts)
	if n == 0 {
		return
	}
	minLat, maxLat = rtts[0], rtts[0]
	var sum time.Duration
	for _, d := range rtts {
		sum += d
		if d < minLat {
			minLat = d
		}
		if d > maxLat {
			maxLat = d
		}
	}
	avgLat = sum / time.Duration(n)
	if n > 1 {
		var jitterSum float64
		for i := 1; i < n; i++ {
			jitterSum += math.Abs(float64(rtts[i].Nanoseconds() - rtts[i-1].Nanoseconds()))
		}
		jitter = time.Duration(jitterSum / float64(n-1))
	}
	return
}

func icmpEcho(ctx context.Context, ipAddr *net.IPAddr, count int, timeout time.Duration, minPerPkt time.Duration) (rtts []time.Duration, rttsMS []float64, err error) {
	conn, err := net.ListenPacket("ip4:icmp", "0.0.0.0")
	if err != nil {
		return nil, nil, err
	}
	defer conn.Close()

	perPacketTimeout := timeout / time.Duration(count)
	if perPacketTimeout < minPerPkt {
		perPacketTimeout = minPerPkt
	}

	id := uint16((os.Getpid() & 0xffff) ^ int(rand.Int32()&0xffff))
	pkt := make([]byte, 64)
	replyBuf := make([]byte, 256)

loop:
	for seq := uint16(1); seq <= uint16(count); seq++ {
		select {
		case <-ctx.Done():
			break loop
		default:
		}
		clear(pkt)
		pkt[0] = 8 // Echo Request
		binary.BigEndian.PutUint16(pkt[4:6], id)
		binary.BigEndian.PutUint16(pkt[6:8], seq)
		binary.BigEndian.PutUint64(pkt[8:16], uint64(time.Now().UnixNano()))
		binary.BigEndian.PutUint16(pkt[2:4], computeICMPChecksum(pkt))

		t0 := time.Now()
		_ = conn.SetDeadline(t0.Add(perPacketTimeout))
		if _, err := conn.WriteTo(pkt, ipAddr); err != nil {
			rttsMS = append(rttsMS, -1.0)
			continue
		}

		received := false
		for {
			n, peer, err := conn.ReadFrom(replyBuf)
			if err != nil {
				break
			}
			rtt := time.Since(t0)
			icmpPkt := stripIPv4Header(replyBuf[:n])
			if len(icmpPkt) < 8 || icmpPkt[0] != 0 || icmpPkt[1] != 0 {
				continue
			}
			replyID := binary.BigEndian.Uint16(icmpPkt[4:6])
			replySeq := binary.BigEndian.Uint16(icmpPkt[6:8])
			if replyID != id || replySeq != seq {
				continue
			}
			// Always verify replying peer IP to avoid raw-socket crosstalk.
			if peerIP, ok := peer.(*net.IPAddr); ok && !peerIP.IP.Equal(ipAddr.IP) {
				continue
			}
			rtts = append(rtts, rtt)
			rttsMS = append(rttsMS, float64(rtt.Microseconds())/1000.0)
			received = true
			break
		}
		if !received {
			rttsMS = append(rttsMS, -1.0)
		}
	}
	return rtts, rttsMS, nil
}

func probeICMP(ctx context.Context, host string, timeout time.Duration) ProbeResult {
	res := ProbeResult{
		Target:    TargetConfig{Target: host, Type: ProbeICMP},
		Timestamp: time.Now(),
	}
	ipAddr, err := net.ResolveIPAddr("ip4", host)
	if err != nil {
		res.LastError = err.Error()
		res.PacketLossRatio = 1.0
		return res
	}

	const count = 3
	rtts, _, err := icmpEcho(ctx, ipAddr, count, timeout, 200*time.Millisecond)
	if err != nil {
		return probeTCPFallback(ctx, host, timeout)
	}
	res.PacketLossRatio = float64(count-len(rtts)) / float64(count)
	if len(rtts) == 0 {
		res.LastError = "100% packet loss (timeout)"
		return res
	}
	res.IsUp = true
	res.MinLatency, res.AvgLatency, res.MaxLatency, res.Jitter = summarizeRTTs(rtts)
	// Report average RTT across received packets rather than only the last packet.
	res.Latency = res.AvgLatency
	return res
}

func probeTCPFallback(ctx context.Context, host string, timeout time.Duration) ProbeResult {
	res := ProbeResult{
		Target:    TargetConfig{Target: host, Type: ProbeICMP},
		Timestamp: time.Now(),
	}
	targetAddr := host
	if !strings.Contains(targetAddr, ":") {
		targetAddr = net.JoinHostPort(targetAddr, "53")
	}
	t0 := time.Now()
	dialer := &net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", targetAddr)
	if err != nil {
		res.LastError = err.Error()
		res.PacketLossRatio = 1.0
		return res
	}
	_ = conn.Close()
	rtt := time.Since(t0)
	res.IsUp = true
	res.Latency, res.MinLatency, res.MaxLatency, res.AvgLatency = rtt, rtt, rtt, rtt
	return res
}

func probeDNS(ctx context.Context, target string, timeout time.Duration) ProbeResult {
	res := ProbeResult{
		Target:    TargetConfig{Target: target, Type: ProbeDNS},
		Timestamp: time.Now(),
	}
	domain := target
	dnsServer := ""
	if strings.Contains(target, "@") {
		parts := strings.SplitN(target, "@", 2)
		domain, dnsServer = parts[0], parts[1]
		if ip := net.ParseIP(dnsServer); ip != nil {
			dnsServer = net.JoinHostPort(ip.String(), "53")
		} else if _, _, err := net.SplitHostPort(dnsServer); err != nil {
			dnsServer = net.JoinHostPort(dnsServer, "53")
		}
	}
	diag := LookupDNS(ctx, domain, dnsServer, timeout)
	if !diag.OK {
		res.LastError = diag.Error
		res.PacketLossRatio = 1.0
		return res
	}
	res.IsUp = true
	res.Latency, res.MinLatency, res.MaxLatency, res.AvgLatency = diag.Latency, diag.Latency, diag.Latency, diag.Latency
	return res
}

var sharedProbeHTTPClient = &http.Client{
	Transport: &http.Transport{
		DisableKeepAlives: true,
		MaxIdleConns:      10,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return errors.New("redirect detected (possible captive portal)")
	},
}

func probeHTTP(ctx context.Context, urlStr string, timeout time.Duration) ProbeResult {
	res := ProbeResult{
		Target:    TargetConfig{Target: urlStr, Type: ProbeHTTP},
		Timestamp: time.Now(),
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, urlStr, nil)
	if err != nil {
		res.LastError = err.Error()
		res.PacketLossRatio = 1.0
		return res
	}
	t0 := time.Now()
	resp, err := sharedProbeHTTPClient.Do(req)
	rtt := time.Since(t0)
	if err != nil {
		res.LastError = err.Error()
		res.PacketLossRatio = 1.0
		return res
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		res.LastError = fmt.Sprintf("HTTP %d unexpected status", resp.StatusCode)
		res.PacketLossRatio = 1.0
		return res
	}
	res.IsUp = true
	res.Latency, res.MinLatency, res.MaxLatency, res.AvgLatency = rtt, rtt, rtt, rtt
	return res
}

func probeTCP(ctx context.Context, addr string, timeout time.Duration) ProbeResult {
	res := ProbeResult{
		Target:    TargetConfig{Target: addr, Type: ProbeTCP},
		Timestamp: time.Now(),
	}
	t0 := time.Now()
	dialer := &net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	rtt := time.Since(t0)
	if err != nil {
		res.LastError = err.Error()
		res.PacketLossRatio = 1.0
		return res
	}
	_ = conn.Close()
	res.IsUp = true
	res.Latency, res.MinLatency, res.MaxLatency, res.AvgLatency = rtt, rtt, rtt, rtt
	return res
}

func RunProbe(ctx context.Context, cfg TargetConfig, timeout time.Duration) ProbeResult {
	switch cfg.Type {
	case ProbeICMP:
		return probeICMP(ctx, cfg.Target, timeout)
	case ProbeDNS:
		return probeDNS(ctx, cfg.Target, timeout)
	case ProbeHTTP:
		return probeHTTP(ctx, cfg.Target, timeout)
	case ProbeTCP:
		return probeTCP(ctx, cfg.Target, timeout)
	default:
		if strings.HasPrefix(cfg.Target, "http://") || strings.HasPrefix(cfg.Target, "https://") {
			return probeHTTP(ctx, cfg.Target, timeout)
		}
		if strings.Contains(cfg.Target, ":") {
			return probeTCP(ctx, cfg.Target, timeout)
		}
		return probeICMP(ctx, cfg.Target, timeout)
	}
}

// PingStats reports on-demand ICMP ping results.
type PingStats struct {
	IsReachable      bool
	PacketLossRatio  float64
	MinLatency       time.Duration
	AvgLatency       time.Duration
	MaxLatency       time.Duration
	Jitter           time.Duration
	RoundTripTimesMS []float64
	LastError        string
}

func PingHost(ctx context.Context, host string, count int, timeout time.Duration) PingStats {
	if count <= 0 {
		count = 4
	}
	if count > 20 {
		count = 20
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	ipAddr, err := net.ResolveIPAddr("ip4", host)
	if err != nil {
		return PingStats{PacketLossRatio: 1.0, LastError: err.Error()}
	}
	rtts, rttsMS, err := icmpEcho(ctx, ipAddr, count, timeout, 150*time.Millisecond)
	if err != nil {
		return PingStats{PacketLossRatio: 1.0, LastError: fmt.Sprintf("raw icmp socket error: %v", err)}
	}
	if len(rtts) == 0 {
		return PingStats{
			PacketLossRatio:  1.0,
			RoundTripTimesMS: rttsMS,
			LastError:        "100% packet loss (host unreachable or timeout)",
		}
	}
	minLat, avgLat, maxLat, jitter := summarizeRTTs(rtts)
	return PingStats{
		IsReachable:      true,
		PacketLossRatio:  float64(count-len(rtts)) / float64(count),
		MinLatency:       minLat,
		AvgLatency:       avgLat,
		MaxLatency:       maxLat,
		Jitter:           jitter,
		RoundTripTimesMS: rttsMS,
	}
}

// DNSLookupResult holds the result of an on-demand DNS resolution diagnostic.
type DNSLookupResult struct {
	OK        bool
	Domain    string
	Server    string
	Addresses []string
	Latency   time.Duration
	Error     string
}

// LookupDNS resolves domain using server (optional host:port; defaults to system resolver).
func LookupDNS(ctx context.Context, domain, server string, timeout time.Duration) DNSLookupResult {
	domain = strings.TrimSpace(domain)
	server = strings.TrimSpace(server)
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	res := DNSLookupResult{Domain: domain, Server: server}
	if domain == "" {
		res.Error = "domain is required"
		return res
	}
	if server != "" {
		if ip := net.ParseIP(server); ip != nil {
			server = net.JoinHostPort(ip.String(), "53")
		} else if _, _, err := net.SplitHostPort(server); err != nil {
			server = net.JoinHostPort(server, "53")
		}
		res.Server = server
	}

	lookupCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	resolver := net.DefaultResolver
	if server != "" {
		resolver = &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
				d := net.Dialer{Timeout: timeout}
				return d.DialContext(ctx, "udp", server)
			},
		}
	}

	t0 := time.Now()
	addrs, err := resolver.LookupHost(lookupCtx, domain)
	res.Latency = time.Since(t0)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.OK = len(addrs) > 0
	res.Addresses = addrs
	if !res.OK {
		res.Error = "no addresses returned"
	}
	return res
}

// TCPCheckResult holds the result of an on-demand TCP port connectivity probe.
type TCPCheckResult struct {
	Open    bool
	Host    string
	Port    int
	Latency time.Duration
	Error   string
}

// CheckTCPPort tests whether host:port accepts a TCP connection.
func CheckTCPPort(ctx context.Context, host string, port int, timeout time.Duration) TCPCheckResult {
	host = strings.TrimSpace(host)
	res := TCPCheckResult{Host: host, Port: port}
	if host == "" || port <= 0 || port > 65535 {
		res.Error = "valid host and port (1-65535) are required"
		return res
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	t0 := time.Now()
	dialer := &net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	res.Latency = time.Since(t0)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	_ = conn.Close()
	res.Open = true
	return res
}
