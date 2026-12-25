package networkmgr

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNetworkMgr_RenderFilesAndConfigurableSets(t *testing.T) {
	tmpDir := t.TempDir()
	devicesPath := filepath.Join(tmpDir, "devices.yaml")
	dhcpHostsPath := filepath.Join(tmpDir, "dnsmasq.dhcp-hosts")
	hostsPath := filepath.Join(tmpDir, "dnsmasq.hosts")
	addressesPath := filepath.Join(tmpDir, "dnsmasq.addresses")
	nftSetsPath := filepath.Join(tmpDir, "nftables-sets.nft")

	seedYAML := `version: 1
nftables_sets:
  - name: iot_devices_requiring_internet
    type: mac
    tags: [allow_internet]
  - name: cast_targets
    type: mac
    tags: [cast_target]
  - name: paused_devices
    type: mac
    tags: [paused]
  - name: special_ips
    type: ip
    devices: [camera-front]
devices: []
dns_records: []
`
	if err := os.WriteFile(devicesPath, []byte(seedYAML), 0644); err != nil {
		t.Fatalf("write seed devices.yaml: %v", err)
	}

	mgr, err := NewManager(Options{
		DevicesPath:          devicesPath,
		DnsmasqDhcpHostsPath: dhcpHostsPath,
		DnsmasqHostsPath:     hostsPath,
		DnsmasqAddressesPath: addressesPath,
		NftablesSetsPath:     nftSetsPath,
		NftablesTable:        "ip filter",
		DisableSystemReload:  true,
	})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	// 1. Add devices with tags and VLANs (including duplicate MAC across VLANs)
	if err := mgr.UpsertDevice(Device{
		ID:        "appletv",
		Name:      "Apple TV",
		MAC:       "aa:bb:cc:dd:ee:01",
		Vlan:      "trusted",
		IP:        "10.100.1.20",
		Hostnames: []string{"appletv", "living-room-appletv"},
		Tags:      []string{"cast_target"},
	}); err != nil {
		t.Fatalf("UpsertDevice failed: %v", err)
	}

	if err := mgr.UpsertDevice(Device{
		ID:        "camera-front",
		Name:      "Front Camera",
		MAC:       "aa:bb:cc:dd:ee:02",
		Vlan:      "cameras",
		IP:        "10.100.3.10",
		Hostnames: []string{"camera-front"},
		Tags:      []string{"allow_internet"},
	}); err != nil {
		t.Fatalf("UpsertDevice failed: %v", err)
	}

	// Same MAC on another VLAN should be deduplicated in nftables sets
	if err := mgr.UpsertDevice(Device{
		ID:        "camera-front-iot",
		Name:      "Front Camera IoT",
		MAC:       "aa:bb:cc:dd:ee:02",
		Vlan:      "iot",
		IP:        "10.100.5.10",
		Hostnames: []string{"camera-front-iot"},
		Tags:      []string{"allow_internet"},
	}); err != nil {
		t.Fatalf("UpsertDevice dup MAC failed: %v", err)
	}

	// 2. Add DNS records
	if err := mgr.UpsertDnsRecord(DnsRecord{
		Name:    "photos",
		IP:      "10.100.1.200",
		Aliases: []string{"photos.home.lan", "immich.home.lan"},
	}); err != nil {
		t.Fatalf("UpsertDnsRecord failed: %v", err)
	}

	if err := mgr.UpsertDnsRecord(DnsRecord{
		Name:    "homelab-ingress",
		IP:      "10.100.20.220",
		Aliases: []string{"*.home.bless.win."},
	}); err != nil {
		t.Fatalf("UpsertDnsRecord (wildcard) failed: %v", err)
	}

	// 3. Verify dhcp-hosts
	dhcpData, err := os.ReadFile(dhcpHostsPath)
	if err != nil {
		t.Fatalf("ReadFile dhcp-hosts failed: %v", err)
	}
	dhcpStr := string(dhcpData)
	if !strings.Contains(dhcpStr, "tag:trusted,aa:bb:cc:dd:ee:01,10.100.1.20,appletv") {
		t.Errorf("missing expected appletv entry in dhcp-hosts: %s", dhcpStr)
	}

	// 4. Verify hosts and addresses
	hostsData, err := os.ReadFile(hostsPath)
	if err != nil {
		t.Fatalf("ReadFile hosts failed: %v", err)
	}
	hostsStr := string(hostsData)
	if !strings.Contains(hostsStr, "10.100.1.20\tappletv living-room-appletv") {
		t.Errorf("missing expected appletv entry in hosts: %s", hostsStr)
	}
	if strings.Contains(hostsStr, "*.home.bless.win") {
		t.Errorf("wildcard alias should not be rendered into hosts file: %s", hostsStr)
	}

	addressesData, err := os.ReadFile(addressesPath)
	if err != nil {
		t.Fatalf("ReadFile addresses failed: %v", err)
	}
	if strings.Count(string(addressesData), "address=/home.bless.win/10.100.20.220") != 1 {
		t.Errorf("expected exactly one wildcard address entry: %s", string(addressesData))
	}

	// 5. Verify configurable nftables sets & deduplication
	nftData, err := os.ReadFile(nftSetsPath)
	if err != nil {
		t.Fatalf("ReadFile nftables-sets failed: %v", err)
	}
	nftStr := string(nftData)
	if !strings.Contains(nftStr, "set cast_targets {") || !strings.Contains(nftStr, "aa:bb:cc:dd:ee:01") {
		t.Errorf("missing aa:bb:cc:dd:ee:01 in cast_targets set: %s", nftStr)
	}
	if strings.Count(nftStr, "aa:bb:cc:dd:ee:02") != 1 {
		t.Errorf("expected aa:bb:cc:dd:ee:02 deduplicated in nftables-sets.nft, got:\n%s", nftStr)
	}
	if !strings.Contains(nftStr, "set special_ips {") || !strings.Contains(nftStr, "10.100.3.10") {
		t.Errorf("missing explicit device IP in special_ips set: %s", nftStr)
	}

	// 6. Test runtime overrides (including an unconfigured guest MAC)
	mgr.SetOverridesProvider(func(_ []Device) []TagOverride {
		return []TagOverride{
			{MAC: "aa:bb:cc:dd:ee:01", Tag: "paused", Action: "add"},
			{MAC: "aa:bb:cc:dd:ee:02", Tag: "allow_internet", Action: "remove"},
			{MAC: "de:ad:be:ef:00:01", Tag: "paused", Action: "add"},
		}
	})
	if err := mgr.ApplyRuntimeChanges(); err != nil {
		t.Fatalf("ApplyRuntimeChanges failed: %v", err)
	}
	nftDataOv, _ := os.ReadFile(nftSetsPath)
	nftOvStr := string(nftDataOv)
	if !strings.Contains(nftOvStr, "de:ad:be:ef:00:01") {
		t.Errorf("expected unconfigured overridden MAC in paused_devices:\n%s", nftOvStr)
	}
	statuses := mgr.GetNftablesSetStatuses()
	for _, st := range statuses {
		if st.Def.Name == "iot_devices_requiring_internet" && len(st.Elements) != 0 {
			t.Errorf("expected allow_internet override remove to empty iot_devices_requiring_internet, got %v", st.Elements)
		}
		if st.Def.Name == "paused_devices" && len(st.Elements) != 2 {
			t.Errorf("expected 2 paused devices, got %v", st.Elements)
		}
	}

	// 7. Validation rejects invalid MAC / IP
	if err := mgr.UpsertDevice(Device{ID: "bad", MAC: "not-a-mac", IP: "10.100.1.99"}); err == nil {
		t.Errorf("expected error for invalid MAC")
	}
	if err := mgr.UpsertDnsRecord(DnsRecord{Name: "bad", IP: "not-an-ip"}); err == nil {
		t.Errorf("expected error for invalid IP")
	}
}

func TestNetworkMgr_InjectionAndFailureRollback(t *testing.T) {
	tmpDir := t.TempDir()
	devicesPath := filepath.Join(tmpDir, "devices.yaml")
	nftSetsPath := filepath.Join(tmpDir, "nftables-sets.nft")

	seedYAML := `version: 1
nftables_sets:
  - name: paused_devices
    type: mac
    tags: [paused]
devices: []
dns_records: []
`
	if err := os.WriteFile(devicesPath, []byte(seedYAML), 0644); err != nil {
		t.Fatalf("write seed: %v", err)
	}

	// Reject invalid nftables table
	if _, err := NewManager(Options{
		DevicesPath:         devicesPath,
		NftablesSetsPath:    nftSetsPath,
		NftablesTable:       "ip filter; flush ruleset",
		DisableSystemReload: true,
	}); err == nil {
		t.Fatal("expected error for injected nftables table")
	}

	mgr, err := NewManager(Options{
		DevicesPath:         devicesPath,
		NftablesSetsPath:    nftSetsPath,
		NftablesTable:       "ip filter",
		DisableSystemReload: true,
	})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	// Reject dnsmasq directive injection in hostname, name, vlan, alias
	if err := mgr.UpsertDevice(Device{
		ID:        "bad-host",
		MAC:       "aa:bb:cc:dd:ee:10",
		IP:        "10.100.1.10",
		Hostnames: []string{"evil\ndhcp-script=/bin/sh"},
	}); err == nil {
		t.Error("expected error for newline in hostname")
	}
	if err := mgr.UpsertDevice(Device{
		ID:   "bad-name",
		Name: "ok,evil",
		MAC:  "aa:bb:cc:dd:ee:10",
		IP:   "10.100.1.10",
	}); err == nil {
		t.Error("expected error for comma in device name")
	}
	if err := mgr.UpsertDevice(Device{
		ID:   "bad-vlan",
		Vlan: "trusted\nfoo",
		MAC:  "aa:bb:cc:dd:ee:10",
		IP:   "10.100.1.10",
	}); err == nil {
		t.Error("expected error for invalid vlan")
	}
	if err := mgr.UpsertDnsRecord(DnsRecord{
		Name:    "good",
		IP:      "10.100.1.50",
		Aliases: []string{"a.lan\naddress=/evil/1.2.3.4"},
	}); err == nil {
		t.Error("expected error for newline in dns alias")
	}

	// Failed dnsmasq validation must not mutate m.cfg or devices.yaml
	mgr.validateDnsmasqFn = func(_, _, _ []byte) error { return fmt.Errorf("syntax error") }
	if err := mgr.UpsertDevice(Device{
		ID:        "dev1",
		MAC:       "aa:bb:cc:dd:ee:11",
		IP:        "10.100.1.11",
		Hostnames: []string{"dev1"},
	}); err == nil {
		t.Fatal("expected dnsmasq validation failure")
	}
	if len(mgr.GetDevices()) != 0 {
		t.Fatalf("expected in-memory devices unchanged after failed validation, got %+v", mgr.GetDevices())
	}
	rawCfg, _ := os.ReadFile(devicesPath)
	if strings.Contains(string(rawCfg), "dev1") {
		t.Fatalf("expected devices.yaml unchanged after failed validation, got:\n%s", string(rawCfg))
	}

	// Failed nftables apply must not overwrite nftables-sets.nft
	mgr.validateDnsmasqFn = func(_, _, _ []byte) error { return nil }
	initialNFT, _ := os.ReadFile(nftSetsPath)
	mgr.applyNftablesFn = func(_ string, _, _ []byte) error { return fmt.Errorf("nft failed") }
	if err := mgr.UpsertDevice(Device{
		ID:        "dev2",
		MAC:       "aa:bb:cc:dd:ee:12",
		IP:        "10.100.1.12",
		Hostnames: []string{"dev2"},
		Tags:      []string{"paused"},
	}); err == nil {
		t.Fatal("expected nftables apply failure")
	}
	afterFailNFT, _ := os.ReadFile(nftSetsPath)
	if string(afterFailNFT) != string(initialNFT) {
		t.Fatalf("expected nftables-sets.nft untouched on apply failure")
	}
	if st := mgr.GetReloadStatus(); st.NftablesOK {
		t.Fatalf("expected NftablesOK=false after apply failure")
	}

	// Once nft succeeds, ApplyRuntimeChanges retries even though no config changed
	mgr.applyNftablesFn = func(_ string, _, _ []byte) error { return nil }
	if err := mgr.ApplyRuntimeChanges(); err != nil {
		t.Fatalf("expected retry ApplyRuntimeChanges to succeed: %v", err)
	}
	afterRetryNFT, _ := os.ReadFile(nftSetsPath)
	if !strings.Contains(string(afterRetryNFT), "aa:bb:cc:dd:ee:12") {
		t.Fatalf("expected nftables-sets.nft updated after retry, got:\n%s", string(afterRetryNFT))
	}
}
