package tsdb

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/blesswinsamuel/lanpilot/internal/lanpilot"
)

type fakeFlows struct {
	mu    sync.Mutex
	flows []lanpilot.FlowStat
}

func (f *fakeFlows) GetFlowStats() []lanpilot.FlowStat {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]lanpilot.FlowStat, len(f.flows))
	copy(out, f.flows)
	return out
}

type fakeDevices struct {
	devices []lanpilot.ArpDeviceEntry
}

func (d *fakeDevices) GetDevices() []lanpilot.ArpDeviceEntry { return d.devices }

type fakeHealth struct {
	health lanpilot.OverallHealth
}

func (h *fakeHealth) GetOverallHealth() lanpilot.OverallHealth { return h.health }

func TestSampler_LanDedupAndFirstSample(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	flows := &fakeFlows{
		flows: []lanpilot.FlowStat{
			// LAN-to-LAN appears in both ingress & egress maps; must be counted once.
			{Direction: "ingress", IPProto: "TCP", SrcIP: "10.0.0.1", DstIP: "10.0.0.2", Bytes: 1000, Packets: 10},
			{Direction: "egress", IPProto: "TCP", SrcIP: "10.0.0.1", DstIP: "10.0.0.2", Bytes: 1000, Packets: 10},
			// WAN download & upload
			{Direction: "egress", IPProto: "UDP", SrcIP: "internet", DstIP: "10.0.0.1", Bytes: 2000, Packets: 20},
			{Direction: "ingress", IPProto: "TCP", SrcIP: "10.0.0.1", DstIP: "internet", Bytes: 500, Packets: 5},
		},
	}
	devs := &fakeDevices{
		devices: []lanpilot.ArpDeviceEntry{
			{HWAddr: "AA:BB:CC:DD:EE:01", IPAddr: "10.0.0.1", Device: "lan", Flag: 2, IsValid: true},
		},
	}
	health := &fakeHealth{health: lanpilot.OverallHealth{IsUp: true, Status: "up"}}

	s := NewSampler(db, flows, devs, health, time.Second)

	// First tick establishes baseline; must NOT emit zero traffic_bytes_rate samples.
	s.SampleOnce()
	now := time.Now()
	res, err := db.QueryRange(MetricTrafficBytesRate, nil, now.Add(-time.Minute), now.Add(time.Minute), 1)
	if err != nil {
		t.Fatalf("QueryRange failed: %v", err)
	}
	if len(res) != 0 {
		t.Fatalf("expected no traffic_bytes_rate samples on baseline tick, got %+v", res)
	}

	// Second tick computes positive rates without double-counting LAN-to-LAN.
	time.Sleep(20 * time.Millisecond)
	flows.mu.Lock()
	flows.flows = []lanpilot.FlowStat{
		{Direction: "ingress", IPProto: "TCP", SrcIP: "10.0.0.1", DstIP: "10.0.0.2", Bytes: 2000, Packets: 20},
		{Direction: "egress", IPProto: "TCP", SrcIP: "10.0.0.1", DstIP: "10.0.0.2", Bytes: 2000, Packets: 20},
		{Direction: "egress", IPProto: "UDP", SrcIP: "internet", DstIP: "10.0.0.1", Bytes: 4000, Packets: 40},
		{Direction: "ingress", IPProto: "TCP", SrcIP: "10.0.0.1", DstIP: "internet", Bytes: 1500, Packets: 15},
	}
	flows.mu.Unlock()
	s.SampleOnce()

	live := s.GetLiveRates()
	if live.TotalLanDownloadBytes != 2000 || live.TotalLanUploadBytes != 2000 {
		t.Errorf("expected LAN bytes 2000/2000 (deduped), got dl=%d ul=%d", live.TotalLanDownloadBytes, live.TotalLanUploadBytes)
	}
	if live.TotalWanDownloadBytes != 4000 || live.TotalWanUploadBytes != 1500 {
		t.Errorf("expected WAN bytes 4000/1500, got dl=%d ul=%d", live.TotalWanDownloadBytes, live.TotalWanUploadBytes)
	}
	if live.TotalDownloadBytes != 6000 || live.TotalUploadBytes != 3500 {
		t.Errorf("expected total bytes 6000/3500, got dl=%d ul=%d", live.TotalDownloadBytes, live.TotalUploadBytes)
	}

	// Verify GetDeviceRates returns defensive copy of slices.
	rates := s.GetDeviceRates()
	r1, ok := rates["10.0.0.1"]
	if !ok || len(r1.Protocols) == 0 {
		t.Fatalf("expected rates for 10.0.0.1 with protocols, got %+v", rates)
	}
	r1.Protocols[0].Protocol = "MUTATED"
	rates2 := s.GetDeviceRates()
	if rates2["10.0.0.1"].Protocols[0].Protocol == "MUTATED" {
		t.Errorf("GetDeviceRates did not deep-copy Protocols slice")
	}
}

func TestSampler_StartAndWait(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	s := NewSampler(db, &fakeFlows{}, &fakeDevices{}, &fakeHealth{}, 25*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	time.Sleep(60 * time.Millisecond)
	cancel()
	s.Wait()
}
