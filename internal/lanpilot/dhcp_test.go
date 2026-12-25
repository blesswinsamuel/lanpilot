package lanpilot

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDnsmasqLeaseParser(t *testing.T) {
	future := time.Now().Add(24 * time.Hour).Unix()
	past := time.Now().Add(-2 * time.Hour).Unix()
	dnsmasqData := fmt.Sprintf(`%d 00:11:22:33:44:55 10.100.1.50 my-pc. 01:00:11:22:33:44:55
%d 66:77:88:99:aa:bb 10.100.1.51 * *
%d 11:22:33:44:55:66 10.100.1.52 expired-pc *
`, future, future, past)
	tmpDir := t.TempDir()
	leasePath := filepath.Join(tmpDir, "dnsmasq.leases")
	if err := os.WriteFile(leasePath, []byte(dnsmasqData), 0644); err != nil {
		t.Fatalf("write dnsmasq file: %v", err)
	}

	reader := NewDHCPLeaseReader(leasePath)
	leases, err := reader.GetLeases()
	if err != nil {
		t.Fatalf("GetLeases error: %v", err)
	}

	if len(leases) != 2 {
		t.Fatalf("expected 2 active leases, got %d", len(leases))
	}

	byIP, byMAC, err := reader.GetLeasesMap()
	if err != nil {
		t.Fatalf("GetLeasesMap error: %v", err)
	}

	if byIP["10.100.1.50"].Hostname != "my-pc" {
		t.Errorf("expected hostname my-pc, got %q", byIP["10.100.1.50"].Hostname)
	}
	if byMAC["66:77:88:99:aa:bb"].Hostname != "" {
		t.Errorf("expected empty hostname for *, got %q", byMAC["66:77:88:99:aa:bb"].Hostname)
	}
}
