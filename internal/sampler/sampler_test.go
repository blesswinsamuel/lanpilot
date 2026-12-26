package sampler

import (
	"testing"
	"time"

	"github.com/blesswinsamuel/lanpilot/internal/collector/ebpf"
	"github.com/blesswinsamuel/lanpilot/internal/collector/neigh"
	"github.com/blesswinsamuel/lanpilot/internal/probe"
)

type fakeFlows struct {
	flows []ebpf.FlowStat
}

func (f *fakeFlows) GetFlowStats() []ebpf.FlowStat { return f.flows }

type fakeDevices struct{}

func (f *fakeDevices) GetDevices() []neigh.ArpDeviceEntry {
	return []neigh.ArpDeviceEntry{{IPAddr: "10.100.10.1", HWAddr: "aa:bb:cc:dd:ee:01", Device: "lan", Flag: 2, IsValid: true}}
}

type fakeHealth struct{}

func (f *fakeHealth) GetOverallHealth() probe.OverallHealth {
	return probe.OverallHealth{Status: "operational", IsUp: true}
}

func TestPerFlowDeltaSurvivesLRUEviction(t *testing.T) {
	ff := &fakeFlows{
		flows: []ebpf.FlowStat{
			{Direction: "ingress", EthProto: "IPv4", IPProto: "TCP", SrcIP: "internet", DstIP: "10.100.10.1", Bytes: 1000, Packets: 10},
			{Direction: "ingress", EthProto: "IPv4", IPProto: "UDP", SrcIP: "internet", DstIP: "10.100.10.1", Bytes: 5000, Packets: 50},
		},
	}
	smp := New(nil, ff, &fakeDevices{}, &fakeHealth{}, nil, 10*time.Second)

	// Baseline tick establishes prevFlows.
	smp.SampleOnce()
	// Simulate 1s passing and the large UDP flow getting evicted from the LRU map,
	// while the TCP flow grew by 4000 bytes.
	smp.prevTime = time.Now().Add(-1 * time.Second)
	ff.flows = []ebpf.FlowStat{
		{Direction: "ingress", EthProto: "IPv4", IPProto: "TCP", SrcIP: "internet", DstIP: "10.100.10.1", Bytes: 5000, Packets: 20},
	}
	smp.SampleOnce()

	rates := smp.GetLiveRates()
	if rates.WanDownloadBytesPerSec <= 0 {
		t.Fatalf("expected positive WAN download rate after unrelated LRU eviction, got %v", rates.WanDownloadBytesPerSec)
	}
	if rates.TotalWanDownloadBytes != 4000 {
		t.Fatalf("expected exact 4000 byte delta, got %d", rates.TotalWanDownloadBytes)
	}
}
