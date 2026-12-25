package lanpilot

import (
	"bytes"
	"net"
	"testing"
)

func TestBuildMagicPacket(t *testing.T) {
	mac, err := net.ParseMAC("aa:bb:cc:dd:ee:ff")
	if err != nil {
		t.Fatalf("parse mac: %v", err)
	}

	pkt, err := BuildMagicPacket(mac)
	if err != nil {
		t.Fatalf("BuildMagicPacket failed: %v", err)
	}
	if len(pkt) != 102 {
		t.Fatalf("expected 102 bytes, got %d", len(pkt))
	}
	if !bytes.Equal(pkt[:6], []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}) {
		t.Errorf("invalid sync stream")
	}
	for i := 0; i < 16; i++ {
		off := 6 + i*6
		if !bytes.Equal(pkt[off:off+6], mac) {
			t.Errorf("repetition %d mismatch", i)
		}
	}

	zeroMac, _ := net.ParseMAC("00:00:00:00:00:00")
	if _, err := BuildMagicPacket(zeroMac); err == nil {
		t.Errorf("expected error for all-zero MAC")
	}
	bcastMac, _ := net.ParseMAC("ff:ff:ff:ff:ff:ff")
	if _, err := BuildMagicPacket(bcastMac); err == nil {
		t.Errorf("expected error for broadcast MAC")
	}
	mcastMac, _ := net.ParseMAC("01:00:5e:00:00:01")
	if _, err := BuildMagicPacket(mcastMac); err == nil {
		t.Errorf("expected error for multicast MAC")
	}
}

func TestCalculateBroadcastIP(t *testing.T) {
	_, ipNet, err := net.ParseCIDR("10.100.1.10/24")
	if err != nil {
		t.Fatalf("parse cidr: %v", err)
	}
	bcast := CalculateBroadcastIP(ipNet)
	if bcast.String() != "10.100.1.255" {
		t.Errorf("expected 10.100.1.255, got %s", bcast.String())
	}
}
