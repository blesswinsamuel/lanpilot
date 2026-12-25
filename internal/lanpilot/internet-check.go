package lanpilot

import (
	"context"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"time"
)

type OutageStore interface {
	RecordOutageStart(status, reason string, startTime time.Time) (int64, error)
	RecordOutageEnd(id int64, endTime time.Time) error
}

type MetricSample struct {
	Metric    string
	Labels    map[string]string
	Timestamp time.Time
	Value     float64
}

type OverallHealth struct {
	Status          string // "operational", "degraded", "down"
	IsUp            bool
	LatencySeconds  float64
	PacketLossRatio float64
	JitterSeconds   float64
	LastChecked     time.Time
}

const failureConfirmThreshold = 2

type InternetChecker struct {
	interval    time.Duration
	timeout     time.Duration
	targets     []*TargetState
	outageStore OutageStore
	sampleSink  func([]MetricSample)

	statusMu        sync.RWMutex
	overall         OverallHealth
	currentOutageID int64
	currentStatus   string
	pendingStatus   string
	pendingCount    int
}

var DefaultTargets = []TargetConfig{
	{Name: "Cloudflare (1.1.1.1)", Target: "1.1.1.1", Type: ProbeICMP},
	{Name: "Google (8.8.8.8)", Target: "8.8.8.8", Type: ProbeICMP},
	{Name: "Quad9 (9.9.9.9)", Target: "9.9.9.9", Type: ProbeICMP},
	{Name: "DNS (cloudflare.com via 1.1.1.1)", Target: "cloudflare.com@1.1.1.1:53", Type: ProbeDNS},
	{Name: "HTTP (Cloudflare 204)", Target: "http://cp.cloudflare.com/generate_204", Type: ProbeHTTP},
}

// ParseTargetConfigs parses comma-separated target definitions, e.g.:
// "icmp:1.1.1.1,dns:google.com@8.8.8.8,http:http://cp.cloudflare.com/generate_204"
func ParseTargetConfigs(raw string) ([]TargetConfig, error) {
	if strings.TrimSpace(raw) == "" {
		return append([]TargetConfig(nil), DefaultTargets...), nil
	}

	parts := strings.Split(raw, ",")
	var configs []TargetConfig
	for _, part := range parts {
		item := strings.TrimSpace(part)
		if item == "" {
			continue
		}

		var cfg TargetConfig
		switch {
		case strings.HasPrefix(item, "icmp:"):
			cfg.Type = ProbeICMP
			cfg.Target = strings.TrimSpace(strings.TrimPrefix(item, "icmp:"))
			cfg.Name = "ICMP (" + cfg.Target + ")"
		case strings.HasPrefix(item, "dns:"):
			cfg.Type = ProbeDNS
			cfg.Target = strings.TrimSpace(strings.TrimPrefix(item, "dns:"))
			if strings.Contains(cfg.Target, "@") {
				parts := strings.SplitN(cfg.Target, "@", 2)
				cfg.Name = "DNS (" + parts[0] + " via " + parts[1] + ")"
			} else {
				cfg.Name = "DNS (" + cfg.Target + ")"
			}
		case strings.HasPrefix(item, "http://"), strings.HasPrefix(item, "https://"):
			cfg.Type = ProbeHTTP
			cfg.Target = item
			cfg.Name = "HTTP (" + cfg.Target + ")"
		case strings.HasPrefix(item, "http:http://"), strings.HasPrefix(item, "http:https://"):
			cfg.Type = ProbeHTTP
			cfg.Target = strings.TrimSpace(strings.TrimPrefix(item, "http:"))
			cfg.Name = "HTTP (" + cfg.Target + ")"
		case strings.HasPrefix(item, "tcp:"):
			cfg.Type = ProbeTCP
			cfg.Target = strings.TrimSpace(strings.TrimPrefix(item, "tcp:"))
			cfg.Name = "TCP (" + cfg.Target + ")"
		case net.ParseIP(item) != nil:
			cfg.Type = ProbeICMP
			cfg.Target = item
			cfg.Name = "ICMP (" + item + ")"
		case strings.Contains(item, ":"):
			cfg.Type = ProbeTCP
			cfg.Target = item
			cfg.Name = "TCP (" + item + ")"
		default:
			cfg.Type = ProbeICMP
			cfg.Target = item
			cfg.Name = "ICMP (" + item + ")"
		}
		if cfg.Target == "" {
			return nil, fmt.Errorf("empty target in %q", item)
		}

		configs = append(configs, cfg)
	}

	if len(configs) == 0 {
		return append([]TargetConfig(nil), DefaultTargets...), nil
	}
	return configs, nil
}

func NewInternetChecker(interval time.Duration, targets []TargetConfig, store OutageStore) *InternetChecker {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	if len(targets) == 0 {
		targets = DefaultTargets
	}

	targetStates := make([]*TargetState, len(targets))
	for i, cfg := range targets {
		targetStates[i] = NewTargetState(cfg)
	}

	checker := &InternetChecker{
		interval:      interval,
		timeout:       2 * time.Second,
		targets:       targetStates,
		outageStore:   store,
		currentStatus: "operational",
		overall: OverallHealth{
			Status: "operational",
			IsUp:   true,
		},
	}

	return checker
}

func (c *InternetChecker) SetOutageStore(store OutageStore) {
	c.statusMu.Lock()
	defer c.statusMu.Unlock()
	c.outageStore = store
}

func (c *InternetChecker) SetSampleSink(sink func([]MetricSample)) {
	c.statusMu.Lock()
	defer c.statusMu.Unlock()
	c.sampleSink = sink
}

func (c *InternetChecker) GetOverallHealth() OverallHealth {
	c.statusMu.RLock()
	defer c.statusMu.RUnlock()
	return c.overall
}

func (c *InternetChecker) GetTargetResults() []ProbeResult {
	c.statusMu.RLock()
	defer c.statusMu.RUnlock()

	results := make([]ProbeResult, len(c.targets))
	for i, t := range c.targets {
		results[i] = t.Snapshot()
	}
	return results
}

func (c *InternetChecker) CheckOnce(ctx context.Context) {
	var wg sync.WaitGroup
	results := make([]ProbeResult, len(c.targets))

	for i, ts := range c.targets {
		wg.Add(1)
		go func(idx int, target TargetConfig) {
			defer wg.Done()
			results[idx] = RunProbe(ctx, target, c.timeout)
		}(i, ts.Config)
	}
	wg.Wait()

	now := time.Now()
	var totalLoss float64
	var latencySum float64
	var latencyCount int
	var jitterSum float64
	var jitterCount int
	upCount := 0
	totalTargets := len(results)

	var samples []MetricSample

	for i, res := range results {
		c.targets[i].Update(res)

		totalLoss += res.PacketLossRatio
		if res.IsUp {
			upCount++
			if res.Latency > 0 {
				latencySum += res.Latency.Seconds()
				latencyCount++
			}
			if res.Jitter > 0 {
				jitterSum += res.Jitter.Seconds()
				jitterCount++
			}
		}

		targetLabel := res.Target.Target
		typeLabel := string(res.Target.Type)

		latSec := res.Latency.Seconds()
		jitterSec := res.Jitter.Seconds()

		samples = append(samples,
			MetricSample{Metric: "internet_latency_seconds", Labels: map[string]string{"target": targetLabel, "type": typeLabel}, Timestamp: now, Value: latSec},
			MetricSample{Metric: "internet_packet_loss_ratio", Labels: map[string]string{"target": targetLabel, "type": typeLabel}, Timestamp: now, Value: res.PacketLossRatio},
			MetricSample{Metric: "internet_jitter_seconds", Labels: map[string]string{"target": targetLabel, "type": typeLabel}, Timestamp: now, Value: jitterSec},
		)
	}

	avgLoss := 0.0
	if totalTargets > 0 {
		avgLoss = totalLoss / float64(totalTargets)
	}
	avgLatency := 0.0
	if latencyCount > 0 {
		avgLatency = latencySum / float64(latencyCount)
	}
	avgJitter := 0.0
	if jitterCount > 0 {
		avgJitter = jitterSum / float64(jitterCount)
	}

	rawStatus := "operational"
	var reason string

	if upCount == 0 || avgLoss >= 0.95 {
		rawStatus = "down"
		reason = fmt.Sprintf("Total network outage: 0/%d targets reachable", totalTargets)
	} else if avgLoss >= 0.10 || upCount < totalTargets || avgLatency > 0.35 {
		rawStatus = "degraded"
		if upCount < totalTargets {
			reason = fmt.Sprintf("%d/%d targets failing (packet loss %.1f%%)", totalTargets-upCount, totalTargets, avgLoss*100)
		} else if avgLoss >= 0.10 {
			reason = fmt.Sprintf("Elevated packet loss: %.1f%%", avgLoss*100)
		} else {
			reason = fmt.Sprintf("Elevated latency: %.1f ms", avgLatency*1000)
		}
	}

	c.statusMu.Lock()
	prevStatus := c.currentStatus
	confirmedStatus := c.confirmStatus(rawStatus)
	c.currentStatus = confirmedStatus
	isUp := confirmedStatus != "down"
	c.overall = OverallHealth{
		Status:          confirmedStatus,
		IsUp:            isUp,
		LatencySeconds:  avgLatency,
		PacketLossRatio: avgLoss,
		JitterSeconds:   avgJitter,
		LastChecked:     now,
	}

	store := c.outageStore
	activeOutageID := c.currentOutageID
	sink := c.sampleSink
	transitioned := confirmedStatus != prevStatus
	if transitioned && activeOutageID > 0 {
		c.currentOutageID = 0
	}
	c.statusMu.Unlock()

	// Perform outage DB writes and logging outside statusMu.
	if transitioned {
		if confirmedStatus == "operational" {
			log.Printf("Internet health transition: %s -> %s (recovered)", prevStatus, confirmedStatus)
		} else {
			log.Printf("Internet health transition: %s -> %s (%s)", prevStatus, confirmedStatus, reason)
		}
		if activeOutageID > 0 && store != nil {
			if err := store.RecordOutageEnd(activeOutageID, now); err != nil {
				log.Printf("warn: failed recording outage end for %d: %v", activeOutageID, err)
			}
		}
		if confirmedStatus != "operational" && store != nil {
			newID, err := store.RecordOutageStart(confirmedStatus, reason, now)
			if err != nil {
				log.Printf("warn: failed recording outage start: %v", err)
			} else {
				c.statusMu.Lock()
				if c.currentStatus == confirmedStatus && c.currentOutageID == 0 {
					c.currentOutageID = newID
				}
				c.statusMu.Unlock()
			}
		}
	}

	statusGaugeVal := 1.0
	if confirmedStatus == "down" {
		statusGaugeVal = 0.0
	} else if confirmedStatus == "degraded" {
		statusGaugeVal = 0.5
	}
	samples = append(samples, MetricSample{
		Metric:    "internet_status",
		Labels:    map[string]string{},
		Timestamp: now,
		Value:     statusGaugeVal,
	})

	// Direct sample insertion to TSDB sink
	if sink != nil && len(samples) > 0 {
		sink(samples)
	}
}

// confirmStatus requires failureConfirmThreshold consecutive non-operational
// checks before entering or switching between degraded/down, while allowing
// immediate recovery to operational. Caller must hold statusMu.
func (c *InternetChecker) confirmStatus(rawStatus string) string {
	if rawStatus == c.currentStatus || rawStatus == "operational" {
		c.pendingStatus = ""
		c.pendingCount = 0
		return rawStatus
	}

	if c.currentStatus == "operational" || rawStatus == c.pendingStatus {
		c.pendingCount++
	} else {
		c.pendingCount = 1
	}
	c.pendingStatus = rawStatus

	if c.pendingCount < failureConfirmThreshold {
		return c.currentStatus
	}
	c.pendingStatus = ""
	c.pendingCount = 0
	return rawStatus
}

func (c *InternetChecker) Start(ctx context.Context) {
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()

	// Run first check immediately
	c.CheckOnce(ctx)

	for {
		select {
		case <-ticker.C:
			c.CheckOnce(ctx)
		case <-ctx.Done():
			return
		}
	}
}
