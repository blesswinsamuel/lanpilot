package conntrack

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseConntrack(t *testing.T) {
	sample := `ipv4     2 tcp      6 431999 ESTABLISHED src=10.100.10.10 dst=142.250.183.14 sport=52341 dport=443 packets=10 bytes=1200 src=142.250.183.14 dst=203.0.113.1 sport=443 dport=52341 packets=20 bytes=54000 [ASSURED] mark=0 use=1
ipv4     2 udp      17 29 src=10.100.50.53 dst=8.8.8.8 sport=53210 dport=53 packets=2 bytes=140 src=8.8.8.8 dst=203.0.113.1 sport=53 dport=53210 packets=2 bytes=320 mark=0 use=1
ipv6     10 tcp     6 120 ESTABLISHED src=2001:0db8::1 dst=2606:4700:4700::1111 sport=40000 dport=443 packets=5 bytes=500 src=2606:4700:4700::1111 dst=2001:0db8::1 sport=443 dport=40000 packets=5 bytes=900 [ASSURED]
`
	entries, err := ParseConntrack(strings.NewReader(sample), "", "", 10)
	if err != nil {
		t.Fatalf("ParseConntrack failed: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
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

	// Prefix non-collision: 10.100.10.1 must NOT match 10.100.10.10.
	noCollision, err := ParseConntrack(strings.NewReader(sample), "10.100.10.1", "", 10)
	if err != nil {
		t.Fatalf("ParseConntrack prefix test failed: %v", err)
	}
	if len(noCollision) != 0 {
		t.Errorf("expected 0 entries for prefix 10.100.10.1, got %+v", noCollision)
	}

	// Canonical IPv6 filter matches non-canonical 2001:0db8::1.
	v6Filtered, err := ParseConntrack(strings.NewReader(sample), "2001:db8::1", "tcp", 10)
	if err != nil {
		t.Fatalf("ParseConntrack IPv6 failed: %v", err)
	}
	if len(v6Filtered) != 1 || v6Filtered[0].SrcIP != "2001:db8::1" {
		t.Errorf("unexpected IPv6 match: %+v", v6Filtered)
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

func buildConntrackFixture(lines int) string {
	var b strings.Builder
	b.Grow(lines * 200)
	for i := range lines {
		proto := "tcp"
		pnum := 6
		state := "ESTABLISHED "
		if i%3 == 0 {
			proto = "udp"
			pnum = 17
			state = ""
		}
		fmt.Fprintf(&b, "ipv4     2 %-4s %2d 431999 %ssrc=10.100.%d.%d dst=142.250.183.%d sport=%d dport=443 packets=10 bytes=%d src=142.250.183.%d dst=203.0.113.1 sport=443 dport=%d packets=20 bytes=%d [ASSURED] mark=0 use=1\n",
			proto, pnum, state, (i/250)%50, i%250+1, i%250+1, 10000+i%50000, i*10+100, i%250+1, 10000+i%50000, i*25+200)
	}
	return b.String()
}

func BenchmarkParseConntrack10k_Unfiltered(b *testing.B) {
	data := buildConntrackFixture(10000)
	b.ResetTimer()
	b.ReportAllocs()
	for range b.N {
		res, err := ParseConntrack(strings.NewReader(data), "", "", 250)
		if err != nil || len(res) != 250 {
			b.Fatalf("unexpected result: len=%d err=%v", len(res), err)
		}
	}
}

func BenchmarkParseConntrack10k_Filtered(b *testing.B) {
	data := buildConntrackFixture(10000)
	b.ResetTimer()
	b.ReportAllocs()
	for range b.N {
		if _, err := ParseConntrack(strings.NewReader(data), "10.100.1.42", "tcp", 250); err != nil {
			b.Fatal(err)
		}
	}
}
