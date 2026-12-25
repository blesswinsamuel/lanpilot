package lanpilot

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGetDevices_IgnoresNullHWAddr(t *testing.T) {
	tmpDir := t.TempDir()
	arpPath := filepath.Join(tmpDir, "arp")
	contents := "IP address       HW type     Flags       HW address            Mask     Device\n192.168.1.20 0x1 0x2 aa:bb:cc:dd:ee:ff * eth0\n192.168.1.21 0x1 0x0 00:00:00:00:00:00 * eth0\n"
	if err := os.WriteFile(arpPath, []byte(contents), 0o600); err != nil {
		t.Fatalf("write test arp file: %v", err)
	}

	collector := NewArpCollector(arpPath)
	devices := collector.GetDevices()

	if len(devices) != 1 {
		t.Fatalf("expected 1 valid device, got %d", len(devices))
	}
	if devices[0].IPAddr != "192.168.1.20" {
		t.Errorf("expected IP 192.168.1.20, got %s", devices[0].IPAddr)
	}
	if devices[0].HWAddr != "aa:bb:cc:dd:ee:ff" {
		t.Errorf("expected MAC aa:bb:cc:dd:ee:ff, got %s", devices[0].HWAddr)
	}
	if !devices[0].IsValid {
		t.Errorf("expected IsValid=true for flag 0x2")
	}
}

func TestGetDevices_BitmaskFlagAndLowercase(t *testing.T) {
	tmpDir := t.TempDir()
	arpPath := filepath.Join(tmpDir, "arp")
	contents := "IP address       HW type     Flags       HW address            Mask     Device\n10.0.0.5 0x1 0x6 AA:BB:CC:DD:EE:01 * br-lan\n10.0.0.6 0x1 0x0 AA:BB:CC:DD:EE:02 * br-lan\n"
	if err := os.WriteFile(arpPath, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	devices := NewArpCollector(arpPath).GetDevices()
	if len(devices) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(devices))
	}
	if !devices[0].IsValid || devices[0].HWAddr != "aa:bb:cc:dd:ee:01" {
		t.Errorf("expected permanent entry valid and lowercased, got %+v", devices[0])
	}
	if devices[1].IsValid {
		t.Errorf("expected flag 0x0 invalid, got %+v", devices[1])
	}
}
