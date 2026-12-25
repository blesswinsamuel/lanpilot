package networkmgr

import (
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	nftIdentRe   = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	validNftFams = []string{"ip", "ip6", "inet", "arp", "bridge", "netdev"}
	validTypeofs = []string{
		"ether saddr",
		"ether daddr",
		"ip saddr",
		"ip daddr",
		"ip6 saddr",
		"ip6 daddr",
	}
	vlanRe    = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)
	dnsNameRe = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*\.?$`)
	tagRe     = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	devIDRe   = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)
)

func ValidateNftablesTable(table string) error {
	parts := strings.Fields(strings.TrimSpace(table))
	if len(parts) != 2 {
		return fmt.Errorf("invalid nftables table %q (expected '<family> <name>')", table)
	}
	if !slices.Contains(validNftFams, parts[0]) {
		return fmt.Errorf("invalid nftables table family %q", parts[0])
	}
	if !nftIdentRe.MatchString(parts[1]) {
		return fmt.Errorf("invalid nftables table name %q", parts[1])
	}
	return nil
}

func validateNftablesSetDef(def NftablesSetDef) error {
	name := strings.TrimSpace(def.Name)
	if !nftIdentRe.MatchString(name) {
		return fmt.Errorf("invalid nftables set name %q", def.Name)
	}
	t := strings.ToLower(strings.TrimSpace(def.Type))
	if t != "" && t != "mac" && t != "ip" && t != "ipv4" {
		return fmt.Errorf("invalid nftables set type %q for set %q", def.Type, name)
	}
	typeof := def.resolvedTypeof()
	if !slices.Contains(validTypeofs, typeof) {
		return fmt.Errorf("invalid nft_typeof %q for set %q", typeof, name)
	}
	for _, tag := range def.Tags {
		if !tagRe.MatchString(strings.TrimSpace(tag)) {
			return fmt.Errorf("invalid tag %q in set %q", tag, name)
		}
	}
	for _, tag := range def.ExcludeTags {
		if !tagRe.MatchString(strings.TrimSpace(tag)) {
			return fmt.Errorf("invalid exclude_tag %q in set %q", tag, name)
		}
	}
	return nil
}

// validateSingleLineToken rejects control chars and dnsmasq delimiter characters.
func validateSafeLabel(field, value string) error {
	for _, r := range value {
		if unicode.IsControl(r) || r == ',' || r == '/' || r == ';' || r == '#' || r == '\n' || r == '\r' || r == '\t' {
			return fmt.Errorf("invalid character %q in %s %q", r, field, value)
		}
	}
	return nil
}

func validateDnsName(name string, allowWildcard bool) error {
	n := strings.TrimSpace(name)
	if n == "" {
		return fmt.Errorf("DNS name cannot be empty")
	}
	if err := validateSafeLabel("dns name", n); err != nil {
		return err
	}
	if strings.HasPrefix(n, "*.") {
		if !allowWildcard {
			return fmt.Errorf("wildcard DNS name %q not allowed", n)
		}
		n = strings.TrimPrefix(n, "*.")
	}
	n = strings.TrimSuffix(n, ".")
	if n == "" || len(n) > 253 || !dnsNameRe.MatchString(n) {
		return fmt.Errorf("invalid DNS name %q", name)
	}
	return nil
}

func validateDeviceInput(dev Device) error {
	if dev.ID != "" {
		if !devIDRe.MatchString(strings.TrimSpace(dev.ID)) {
			return fmt.Errorf("invalid device id %q", dev.ID)
		}
	}
	if dev.Name != "" {
		if err := validateSafeLabel("device name", dev.Name); err != nil {
			return err
		}
	}
	if dev.Vlan != "" && !vlanRe.MatchString(strings.TrimSpace(dev.Vlan)) {
		return fmt.Errorf("invalid vlan %q", dev.Vlan)
	}
	if strings.TrimSpace(dev.MAC) != "" {
		if _, err := net.ParseMAC(strings.TrimSpace(dev.MAC)); err != nil {
			return fmt.Errorf("invalid MAC address %q: %w", dev.MAC, err)
		}
	}
	if strings.TrimSpace(dev.IP) != "" {
		ip := net.ParseIP(strings.TrimSpace(dev.IP))
		if ip == nil || ip.To4() == nil {
			return fmt.Errorf("invalid IPv4 address %q", dev.IP)
		}
	}
	if strings.TrimSpace(dev.MAC) == "" && strings.TrimSpace(dev.IP) == "" {
		return fmt.Errorf("device requires at least a MAC or IP address")
	}
	for _, h := range dev.Hostnames {
		if err := validateDnsName(h, true); err != nil {
			return fmt.Errorf("device hostname: %w", err)
		}
	}
	for _, tag := range dev.Tags {
		if !tagRe.MatchString(strings.TrimSpace(tag)) {
			return fmt.Errorf("invalid device tag %q", tag)
		}
	}
	return nil
}

func validateDnsRecordInput(rec DnsRecord) error {
	if err := validateDnsName(rec.Name, true); err != nil {
		return fmt.Errorf("DNS record name: %w", err)
	}
	ip := net.ParseIP(strings.TrimSpace(rec.IP))
	if ip == nil {
		return fmt.Errorf("invalid IP address %q", rec.IP)
	}
	for _, alias := range rec.Aliases {
		if err := validateDnsName(alias, true); err != nil {
			return fmt.Errorf("DNS record alias: %w", err)
		}
	}
	return nil
}

func validateConfig(cfg DevicesConfig) error {
	for i, dev := range cfg.Devices {
		if err := validateDeviceInput(dev); err != nil {
			return fmt.Errorf("devices[%d] (%s): %w", i, dev.ID, err)
		}
	}
	for i, rec := range cfg.DnsRecords {
		if err := validateDnsRecordInput(rec); err != nil {
			return fmt.Errorf("dns_records[%d] (%s): %w", i, rec.Name, err)
		}
	}
	seenSets := make(map[string]bool, len(cfg.NftablesSets))
	for i, def := range cfg.NftablesSets {
		if err := validateNftablesSetDef(def); err != nil {
			return fmt.Errorf("nftables_sets[%d] (%s): %w", i, def.Name, err)
		}
		if seenSets[def.Name] {
			return fmt.Errorf("duplicate nftables set name %q", def.Name)
		}
		seenSets[def.Name] = true
	}
	return nil
}

func sanitizeNftElement(setType, raw string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return "", false
	}
	if setType == "ip" {
		ip := net.ParseIP(v)
		if ip == nil || ip.To4() == nil {
			return "", false
		}
		return ip.To4().String(), true
	}
	hw, err := net.ParseMAC(v)
	if err != nil {
		return "", false
	}
	return strings.ToLower(hw.String()), true
}

func cloneDevice(d Device) Device {
	out := d
	if d.Hostnames != nil {
		out.Hostnames = slices.Clone(d.Hostnames)
	}
	if d.Tags != nil {
		out.Tags = slices.Clone(d.Tags)
	}
	return out
}

func cloneDnsRecord(r DnsRecord) DnsRecord {
	out := r
	if r.Aliases != nil {
		out.Aliases = slices.Clone(r.Aliases)
	}
	return out
}

func cloneNftSetDef(s NftablesSetDef) NftablesSetDef {
	out := s
	if s.Tags != nil {
		out.Tags = slices.Clone(s.Tags)
	}
	if s.ExcludeTags != nil {
		out.ExcludeTags = slices.Clone(s.ExcludeTags)
	}
	if s.Devices != nil {
		out.Devices = slices.Clone(s.Devices)
	}
	return out
}

func cloneConfig(cfg DevicesConfig) DevicesConfig {
	out := DevicesConfig{
		Version:      cfg.Version,
		Devices:      make([]Device, len(cfg.Devices)),
		DnsRecords:   make([]DnsRecord, len(cfg.DnsRecords)),
		NftablesSets: make([]NftablesSetDef, len(cfg.NftablesSets)),
	}
	for i, d := range cfg.Devices {
		out.Devices[i] = cloneDevice(d)
	}
	for i, r := range cfg.DnsRecords {
		out.DnsRecords[i] = cloneDnsRecord(r)
	}
	for i, s := range cfg.NftablesSets {
		out.NftablesSets[i] = cloneNftSetDef(s)
	}
	return out
}
