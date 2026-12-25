package networkmgr

import (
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
