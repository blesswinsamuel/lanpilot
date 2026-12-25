package lanpilot

import (
	"context"
	"sync"
	"testing"
	"time"
)

type mockOutageStore struct {
	mu      sync.Mutex
	outages []mockOutage
	nextID  int64
}

type mockOutage struct {
	id     int64
	status string
	reason string
	start  time.Time
	end    time.Time
}

func (m *mockOutageStore) RecordOutageStart(status, reason string, startTime time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	m.outages = append(m.outages, mockOutage{
		id:     m.nextID,
		status: status,
		reason: reason,
		start:  startTime,
	})
	return m.nextID, nil
}

func (m *mockOutageStore) RecordOutageEnd(id int64, endTime time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.outages {
		if m.outages[i].id == id {
			m.outages[i].end = endTime
			return nil
		}
	}
	return nil
}

func TestParseTargetConfigs(t *testing.T) {
	// 1. Empty string defaults
	cfgs, err := ParseTargetConfigs("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfgs) != 5 {
		t.Fatalf("expected 5 default targets, got %d", len(cfgs))
	}

	// 2. Custom string parsing
	raw := "icmp:1.0.0.1,dns:google.com@8.8.8.8,http:http://example.com/204,tcp:127.0.0.1:8080"
	cfgs, err = ParseTargetConfigs(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfgs) != 4 {
		t.Fatalf("expected 4 targets, got %d", len(cfgs))
	}

	if cfgs[0].Type != ProbeICMP || cfgs[0].Target != "1.0.0.1" {
		t.Errorf("expected icmp 1.0.0.1, got %+v", cfgs[0])
	}
	if cfgs[1].Type != ProbeDNS || cfgs[1].Target != "google.com@8.8.8.8" || cfgs[1].Name != "DNS (google.com via 8.8.8.8)" {
		t.Errorf("expected dns google.com@8.8.8.8, got %+v", cfgs[1])
	}
	if cfgs[2].Type != ProbeHTTP || cfgs[2].Target != "http://example.com/204" {
		t.Errorf("expected http example.com, got %+v", cfgs[2])
	}
	if cfgs[3].Type != ProbeTCP || cfgs[3].Target != "127.0.0.1:8080" {
		t.Errorf("expected tcp 127.0.0.1:8080, got %+v", cfgs[3])
	}
}

func TestProbeDNS_CustomServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	res := probeDNS(ctx, "cloudflare.com@1.1.1.1:53", 2*time.Second)
	if res.IsUp && res.Latency <= 0 {
		t.Errorf("expected positive latency on successful DNS probe, got %v", res.Latency)
	}
}

func TestInternetChecker_StateTransitionsAndOutagePersistence(t *testing.T) {
	store := &mockOutageStore{}

	targets := []TargetConfig{
		{Name: "Target 1", Target: "127.0.0.1:9", Type: ProbeTCP}, // unreachable echo port
	}

	checker := NewInternetChecker(1*time.Second, targets, store)

	var receivedSamples []MetricSample
	checker.SetSampleSink(func(samples []MetricSample) {
		receivedSamples = append(receivedSamples, samples...)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// First failing check should not trigger a transition or outage record
	checker.CheckOnce(ctx)

	health := checker.GetOverallHealth()
	if !health.IsUp || health.Status != "operational" {
		t.Errorf("expected single failing check to stay operational, got %+v", health)
	}
	store.mu.Lock()
	if len(store.outages) != 0 {
		t.Fatalf("expected 0 outages after single failure, got %d", len(store.outages))
	}
	store.mu.Unlock()

	// Verify sample sink received operational internet_status metric on unconfirmed failure
	var foundStatus bool
	for _, s := range receivedSamples {
		if s.Metric == "internet_status" {
			foundStatus = true
			if s.Value != 1.0 {
				t.Errorf("expected internet_status 1.0 after single failure, got %v", s.Value)
			}
		}
	}
	if !foundStatus {
		t.Errorf("expected internet_status sample to be emitted to sink")
	}

	// Second consecutive failing check confirms the outage
	receivedSamples = nil
	checker.CheckOnce(ctx)

	health = checker.GetOverallHealth()
	if health.IsUp {
		t.Errorf("expected consecutive unreachable checks to result in down health, got %+v", health)
	}
	if health.Status != "down" {
		t.Errorf("expected down status, got %s", health.Status)
	}

	// Verify outage is recorded
	store.mu.Lock()
	if len(store.outages) != 1 {
		t.Fatalf("expected 1 outage recorded, got %d", len(store.outages))
	}
	if store.outages[0].status != "down" {
		t.Errorf("expected down status in outage record, got %s", store.outages[0].status)
	}
	store.mu.Unlock()

	// Verify sample sink received down status metric
	foundStatus = false
	for _, s := range receivedSamples {
		if s.Metric == "internet_status" {
			foundStatus = true
			if s.Value != 0.0 {
				t.Errorf("expected internet_status 0.0 after confirmed outage, got %v", s.Value)
			}
		}
	}
	if !foundStatus {
		t.Errorf("expected internet_status sample to be emitted to sink")
	}
}

func TestInternetChecker_ConfirmStatus(t *testing.T) {
	t0 := time.Unix(1000, 0)
	step := func(c *InternetChecker, raw, reason string, at time.Time) (string, time.Time, bool) {
		c.statusMu.Lock()
		defer c.statusMu.Unlock()
		st, _, start, changed := c.confirmStatus(raw, reason, at)
		c.currentStatus = st
		return st, start, changed
	}

	t.Run("ignores single degraded blip", func(t *testing.T) {
		c := NewInternetChecker(15*time.Second, nil, nil)

		if st, _, changed := step(c, "degraded", "1/5 failing", t0); changed || st != "operational" {
			t.Fatalf("check 1: got (%s, %v), want (operational, false)", st, changed)
		}
		if st, _, changed := step(c, "operational", "", t0.Add(15*time.Second)); changed || st != "operational" {
			t.Fatalf("check 2: got (%s, %v), want (operational, false)", st, changed)
		}
	})

	t.Run("confirms degraded after two consecutive failures and recovers immediately", func(t *testing.T) {
		c := NewInternetChecker(15*time.Second, nil, nil)

		step(c, "degraded", "1/5 failing", t0)
		st, start, changed := step(c, "degraded", "1/5 failing", t0.Add(15*time.Second))
		if !changed || st != "degraded" || !start.Equal(t0) {
			t.Fatalf("check 2: got (%s, %v, %v), want (degraded, %v, true)", st, start, changed, t0)
		}

		t2 := t0.Add(30 * time.Second)
		st, start, changed = step(c, "operational", "", t2)
		if !changed || st != "operational" || !start.Equal(t2) {
			t.Fatalf("recovery: got (%s, %v, %v), want (operational, %v, true)", st, start, changed, t2)
		}
	})

	t.Run("escalates degraded then down on second consecutive non-operational check", func(t *testing.T) {
		c := NewInternetChecker(15*time.Second, nil, nil)

		step(c, "degraded", "1/5 failing", t0)
		st, start, changed := step(c, "down", "0/5 reachable", t0.Add(15*time.Second))
		if !changed || st != "down" || !start.Equal(t0) {
			t.Fatalf("check 2: got (%s, %v, %v), want (down, %v, true)", st, start, changed, t0)
		}
	})

	t.Run("ignores single down blip while already degraded", func(t *testing.T) {
		c := NewInternetChecker(15*time.Second, nil, nil)
		step(c, "degraded", "1/5 failing", t0)
		step(c, "degraded", "1/5 failing", t0.Add(15*time.Second))

		t2 := t0.Add(30 * time.Second)
		if st, _, changed := step(c, "down", "0/5 reachable", t2); changed || st != "degraded" {
			t.Fatalf("single down blip: got (%s, %v), want (degraded, false)", st, changed)
		}
		if st, _, changed := step(c, "degraded", "1/5 failing", t0.Add(45*time.Second)); changed || st != "degraded" {
			t.Fatalf("back to degraded: got (%s, %v), want (degraded, false)", st, changed)
		}

		// Two consecutive down checks do transition to down starting at first down check
		t4 := t0.Add(60 * time.Second)
		step(c, "down", "0/5 reachable", t4)
		st, start, changed := step(c, "down", "0/5 reachable", t0.Add(75*time.Second))
		if !changed || st != "down" || !start.Equal(t4) {
			t.Fatalf("confirmed down: got (%s, %v, %v), want (down, %v, true)", st, start, changed, t4)
		}
	})
}
