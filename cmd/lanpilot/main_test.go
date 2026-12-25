package main

import (
	"compress/gzip"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1/lanpilotv1connect"
)


func TestParseLANSubnet_DefaultsWhenEmpty(t *testing.T) {
	gotIP, gotMask, err := parseLANSubnet("")
	if err != nil {
		t.Fatalf("parseLANSubnet returned error: %v", err)
	}

	_, parsed, err := net.ParseCIDR(defaultLANSubnetCIDR)
	if err != nil {
		t.Fatalf("ParseCIDR failed for test default: %v", err)
	}
	wantIP := binary.LittleEndian.Uint32(parsed.IP.To4())
	wantMask := binary.LittleEndian.Uint32(parsed.Mask)

	if gotIP != wantIP || gotMask != wantMask {
		t.Fatalf("unexpected subnet values: got (%#x, %#x) want (%#x, %#x)", gotIP, gotMask, wantIP, wantMask)
	}
}

func TestParseLANSubnet_InvalidIPv6CIDR(t *testing.T) {
	if _, _, err := parseLANSubnet("2001:db8::/64"); err == nil {
		t.Fatal("expected error for IPv6 CIDR")
	}
}

func TestParseDurationWithDefault(t *testing.T) {
	fallback := 30 * time.Minute
	got, err := parseDurationWithDefault("", fallback)
	if err != nil {
		t.Fatalf("parseDurationWithDefault returned error: %v", err)
	}
	if got != fallback {
		t.Fatalf("expected fallback %v, got %v", fallback, got)
	}

	got, err = parseDurationWithDefault("10m", fallback)
	if err != nil {
		t.Fatalf("parseDurationWithDefault returned error: %v", err)
	}
	if got != 10*time.Minute {
		t.Fatalf("expected 10m, got %v", got)
	}

	if _, err := parseDurationWithDefault("not-a-duration", fallback); err == nil {
		t.Fatal("expected parse error for invalid duration")
	}
}

func TestParseBoolWithDefault(t *testing.T) {
	if !parseBoolWithDefault("", true) {
		t.Errorf("expected default true")
	}
	if parseBoolWithDefault("", false) {
		t.Errorf("expected default false")
	}
	if !parseBoolWithDefault("true", false) || !parseBoolWithDefault("1", false) || !parseBoolWithDefault("yes", false) {
		t.Errorf("expected truthy values to parse true")
	}
	if parseBoolWithDefault("false", true) || parseBoolWithDefault("0", true) || parseBoolWithDefault("no", true) {
		t.Errorf("expected falsy values to parse false")
	}
}

func TestParseDomains(t *testing.T) {
	got := parseDomains(" home.example.com, vpn.example.com , ,foo.bar.org ")
	want := []string{"home.example.com", "vpn.example.com", "foo.bar.org"}
	if len(got) != len(want) {
		t.Fatalf("expected %d domains, got %d", len(want), len(got))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("expected domain %s, got %s", want[i], got[i])
		}
	}
}


func TestGzipMiddleware(t *testing.T) {
	largeBody := strings.Repeat("lanpilot-rpc-payload-", 120)
	smallBody := "ok"

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/small" {
			_, _ = w.Write([]byte(smallBody))
			return
		}
		_, _ = w.Write([]byte(largeBody))
	})
	h := gzipMiddleware(inner)

	// Large unary body -> gzipped
	reqLarge := httptest.NewRequest(http.MethodPost, "/lanpilot.v1.LanpilotService/ListDevices", nil)
	reqLarge.Header.Set("Accept-Encoding", "gzip")
	recLarge := httptest.NewRecorder()
	h.ServeHTTP(recLarge, reqLarge)
	if recLarge.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip encoding, got %q", recLarge.Header().Get("Content-Encoding"))
	}
	zr, err := gzip.NewReader(recLarge.Body)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	got, err := io.ReadAll(zr)
	zr.Close()
	if err != nil || string(got) != largeBody {
		t.Fatalf("decoded body mismatch (err=%v)", err)
	}

	// Small body -> raw
	reqSmall := httptest.NewRequest(http.MethodPost, "/small", nil)
	reqSmall.Header.Set("Accept-Encoding", "gzip")
	recSmall := httptest.NewRecorder()
	h.ServeHTTP(recSmall, reqSmall)
	if recSmall.Header().Get("Content-Encoding") != "" || recSmall.Body.String() != smallBody {
		t.Errorf("expected raw small body, got enc=%q body=%q", recSmall.Header().Get("Content-Encoding"), recSmall.Body.String())
	}

	// StreamLiveStats -> bypassed
	reqStream := httptest.NewRequest(http.MethodPost, lanpilotv1connect.LanpilotServiceStreamLiveStatsProcedure, nil)
	reqStream.Header.Set("Accept-Encoding", "gzip")
	recStream := httptest.NewRecorder()
	h.ServeHTTP(recStream, reqStream)
	if recStream.Header().Get("Content-Encoding") != "" || recStream.Body.String() != largeBody {
		t.Errorf("expected StreamLiveStats bypassed, got enc=%q len=%d", recStream.Header().Get("Content-Encoding"), recStream.Body.Len())
	}
}
