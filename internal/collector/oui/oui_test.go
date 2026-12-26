package oui

import (
	"testing"
)

func TestVendorLookup(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"00:00:0c:12:34:56", "Cisco Systems, Inc"},
		{"00-00-0C-AA-BB-CC", "Cisco Systems, Inc"},
		{"00000c", "Cisco Systems, Inc"},
		{"28:6f:b9:11:22:33", "Nokia Shanghai Bell Co., Ltd."},
		{"0000.0c12.3456", "Cisco Systems, Inc"},
		{"", ""},
		{"00:11", ""},
		{"zz:zz:zz:00:00:00", ""},
		{"02:00:00:00:00:00", ""},
	}
	for _, tc := range cases {
		got := Vendor(tc.in)
		if got != tc.want {
			t.Errorf("Vendor(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func BenchmarkVendor(b *testing.B) {
	// Warm loadOnce
	_ = Vendor("28:6f:b9:11:22:33")
	macs := []string{
		"00:00:0c:12:34:56",
		"28:6f:b9:aa:bb:cc",
		"9c:76:0e:38:6c:30",
		"02:00:00:00:00:00",
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := range b.N {
		_ = Vendor(macs[i&3])
	}
}
