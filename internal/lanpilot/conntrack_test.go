package lanpilot

import (
	"strings"
	"testing"
)

func TestParseConntrack(t *testing.T) {
	sample := `ipv4     2 tcp      6 431999 ESTABLISHED src=10.100.10.10 dst=142.250.183.14 sport=52341 dport=443 packets=10 bytes=1200 src=142.250.183.14 dst=203.0.113.1 sport=443 dport=52341 packets=20 bytes=54000 [ASSURED] mark=0 use=1
ipv4     2 udp      17 29 src=10.100.50.53 dst=8.8.8.8 sport=53210 dport=53 packets=2 bytes=140 src=8.8.8.8 dst=203.0.113.1 sport=53 dport=53210 packets=2 bytes=320 mark=0 use=1
`
	entries, err := ParseConntrack(strings.NewReader(sample), "", "", 10)
	if err != nil {
		t.Fatalf("ParseConntrack failed: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	if entries[0].Protocol != "TCP" || entries[0].BytesRecv != 54000 || entries[0].BytesSent != 1200 {
		t.Errorf("unexpected top entry: %+v", entries[0])
	}
	if entries[0].SrcIP != "10.100.10.10" || entries[0].DstPort != 443 || entries[0].State != "ESTABLISHED" {
		t.Errorf("unexpected tuple fields: %+v", entries[0])
	}

	filtered, err := ParseConntrack(strings.NewReader(sample), "10.100.50.53", "udp", 10)
	if err != nil {
		t.Fatalf("ParseConntrack filtered failed: %v", err)
	}
	if len(filtered) != 1 || filtered[0].DstPort != 53 {
		t.Errorf("unexpected filtered entries: %+v", filtered)
	}

	// Reply-tuple IP filter (e.g. WAN NAT IP 203.0.113.1)
	natFiltered, err := ParseConntrack(strings.NewReader(sample), "203.0.113.1", "tcp", 2000)
	if err != nil {
		t.Fatalf("ParseConntrack NAT filtered failed: %v", err)
	}
	if len(natFiltered) != 1 || natFiltered[0].SrcIP != "10.100.10.10" {
		t.Errorf("expected reply-tuple match, got %+v", natFiltered)
	}
}
