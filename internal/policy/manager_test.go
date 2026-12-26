package policy

import (
	"path/filepath"
	"sync"
	"testing"
)

func TestConcurrentUpsertsDoNotLoseUpdates(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(Options{
		DevicesPath:         filepath.Join(dir, "devices.yaml"),
		DisableSystemReload: true,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	const n = 10
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := "dev-" + string(rune('a'+idx))
			ip := "10.100.10." + string(rune('1'+idx))
			if idx == 9 {
				ip = "10.100.10.20"
			}
			mac := "aa:bb:cc:dd:ee:0" + string(rune('0'+idx))
			if err := mgr.UpsertDeviceByID("", Device{ID: id, Name: id, MAC: mac, IP: ip}); err != nil {
				t.Errorf("UpsertDeviceByID %s: %v", id, err)
			}
		}(i)
	}
	wg.Wait()

	devs := mgr.GetDevices()
	if len(devs) != n {
		t.Fatalf("expected %d devices after concurrent upserts, got %d", n, len(devs))
	}
}

func TestRenderedConfigInspector(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(Options{
		DevicesPath:         filepath.Join(dir, "devices.yaml"),
		DisableSystemReload: true,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if err := mgr.UpsertDeviceByID("", Device{
		ID:        "nas",
		Name:      "nas",
		MAC:       "aa:bb:cc:dd:ee:11",
		IP:        "10.100.10.50",
		Hostnames: []string{"nas.lan"},
	}); err != nil {
		t.Fatalf("UpsertDeviceByID: %v", err)
	}
	rc := mgr.GetRenderedConfig()
	if rc.DnsmasqDhcpHosts == "" || rc.DnsmasqHosts == "" || rc.DevicesYAML == "" {
		t.Fatalf("expected rendered config outputs to be populated, got %+v", rc)
	}
}
