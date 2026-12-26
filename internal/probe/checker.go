package probe

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/blesswinsamuel/lanpilot/internal/events"
	"github.com/blesswinsamuel/lanpilot/internal/store"
)

type OutageStore interface {
	RecordOutageStart(status, reason string, startTime time.Time) (int64, error)
	RecordOutageEnd(id int64, endTime time.Time) error
}

type ProbeStore interface {
	OutageStore
	RecordProbeBatch(overall store.InternetStatusSample, targets []store.ProbeSample) error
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

var DefaultTargets = []TargetConfig{
	{Name: "Cloudflare (1.1.1.1)", Target: "1.1.1.1", Type: ProbeICMP},
	{Name: "Google (8.8.8.8)", Target: "8.8.8.8", Type: ProbeICMP},
	{Name: "Quad9 (9.9.9.9)", Target: "9.9.9.9", Type: ProbeICMP},
	{Name: "DNS (cloudflare.com via 1.1.1.1)", Target: "cloudflare.com@1.1.1.1:53", Type: ProbeDNS},
	{Name: "HTTP (Cloudflare 204)", Target: "http://cp.cloudflare.com/generate_204", Type: ProbeHTTP},
}

func ParseTargetConfigs(raw string) ([]TargetConfig, error) {
	if strings.TrimSpace(raw) == "" {
		return append([]TargetConfig(nil), DefaultTargets...), nil
	}
	var configs []TargetConfig
	for _, part := range strings.Split(raw, ",") {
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
			if host, srv, ok := strings.Cut(cfg.Target, "@"); ok {
				cfg.Name = "DNS (" + host + " via " + srv + ")"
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

type InternetChecker struct {
	interval time.Duration
	timeout  time.Duration
	targets  []*TargetState
	store    ProbeStore
	bus      *events.Bus

	statusMu        sync.RWMutex
	overall         OverallHealth
	currentOutageID int64
	currentStatus   string
	pendingStatus   string
	pendingCount    int
}

func NewInternetChecker(interval time.Duration, targets []TargetConfig, ps ProbeStore, bus *events.Bus) *InternetChecker {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	if len(targets) == 0 {
		targets = DefaultTargets
	}
	states := make([]*TargetState, len(targets))
	for i, cfg := range targets {
		states[i] = NewTargetState(cfg)
	}
	return &InternetChecker{
		interval:      interval,
		timeout:       2 * time.Second,
		targets:       states,
		store:         ps,
		bus:           bus,
		currentStatus: "operational",
		overall:       OverallHealth{Status: "operational", IsUp: true},
	}
}

func (c *InternetChecker) GetOverallHealth() OverallHealth {
	c.statusMu.RLock()
	defer c.statusMu.RUnlock()
	return c.overall
}

func (c *InternetChecker) GetTargetResults() []ProbeResult {
	c.statusMu.RLock()
	defer c.statusMu.RUnlock()
	out := make([]ProbeResult, len(c.targets))
	for i, t := range c.targets {
		out[i] = t.Snapshot()
	}
	return out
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
	var totalLoss, latSum, jitSum float64
	var latCount, jitCount, upCount int
	samples := make([]store.ProbeSample, len(results))

	for i, res := range results {
		c.targets[i].Update(res)
		totalLoss += res.PacketLossRatio
		if res.IsUp {
			upCount++
			if res.Latency > 0 {
				latSum += res.Latency.Seconds()
				latCount++
			}
			if res.Jitter > 0 {
				jitSum += res.Jitter.Seconds()
				jitCount++
			}
		}
		samples[i] = store.ProbeSample{
			Target:    res.Target.Target,
			ProbeType: string(res.Target.Type),
			Timestamp: now,
			IsUp:      res.IsUp,
			LatencyMS: float64(res.Latency.Microseconds()) / 1000.0,
			JitterMS:  float64(res.Jitter.Microseconds()) / 1000.0,
			LossRatio: res.PacketLossRatio,
		}
	}

	totalTargets := len(results)
	avgLoss := 0.0
	if totalTargets > 0 {
		avgLoss = totalLoss / float64(totalTargets)
	}
	avgLatency := 0.0
	if latCount > 0 {
		avgLatency = latSum / float64(latCount)
	}
	avgJitter := 0.0
	if jitCount > 0 {
		avgJitter = jitSum / float64(jitCount)
	}

	rawStatus := "operational"
	reason := ""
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
	confirmed := c.confirmStatus(rawStatus)
	c.currentStatus = confirmed
	c.overall = OverallHealth{
		Status:          confirmed,
		IsUp:            confirmed != "down",
		LatencySeconds:  avgLatency,
		PacketLossRatio: avgLoss,
		JitterSeconds:   avgJitter,
		LastChecked:     now,
	}
	activeOutageID := c.currentOutageID
	transitioned := confirmed != prevStatus
	if transitioned && activeOutageID > 0 {
		c.currentOutageID = 0
	}
	c.statusMu.Unlock()

	if transitioned {
		slog.Info("internet health transition", "from", prevStatus, "to", confirmed, "reason", reason)
		if activeOutageID > 0 && c.store != nil {
			if err := c.store.RecordOutageEnd(activeOutageID, now); err != nil {
				slog.Warn("record outage end failed", "id", activeOutageID, "err", err)
			}
		}
		if confirmed != "operational" && c.store != nil {
			if newID, err := c.store.RecordOutageStart(confirmed, reason, now); err == nil {
				c.statusMu.Lock()
				if c.currentStatus == confirmed && c.currentOutageID == 0 {
					c.currentOutageID = newID
				}
				c.statusMu.Unlock()
			}
		}
		if c.bus != nil {
			sev := events.SeverityInfo
			title := "WAN recovered"
			msg := fmt.Sprintf("Internet connectivity returned to operational (avg latency %.1f ms).", avgLatency*1000)
			if confirmed == "degraded" {
				sev = events.SeverityWarn
				title = "WAN degraded"
				msg = reason
			} else if confirmed == "down" {
				sev = events.SeverityError
				title = "WAN outage"
				msg = reason
			}
			c.bus.Publish(events.Event{
				Timestamp: now,
				Kind:      events.KindWanTransition,
				Severity:  sev,
				Title:     title,
				Message:   msg,
				Target:    "wan",
			})
		}
	}

	statusCode := 1.0
	if confirmed == "down" {
		statusCode = 0.0
	} else if confirmed == "degraded" {
		statusCode = 0.5
	}
	if c.store != nil {
		if err := c.store.RecordProbeBatch(store.InternetStatusSample{
			Timestamp:  now,
			StatusCode: statusCode,
			LatencyMS:  avgLatency * 1000.0,
			JitterMS:   avgJitter * 1000.0,
			LossRatio:  avgLoss,
		}, samples); err != nil {
			slog.Warn("record probe batch failed", "err", err)
		}
	}
}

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

// Run runs the internet reachability loop until ctx is cancelled.
func (c *InternetChecker) Run(ctx context.Context) {
	c.CheckOnce(ctx)
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			c.CheckOnce(ctx)
		case <-ctx.Done():
			return
		}
	}
}
