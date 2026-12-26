package policy

import (
	"strings"
	"time"

	"github.com/blesswinsamuel/lanpilot/internal/events"
)

type Device struct {
	ID        string   `yaml:"id" json:"id"`
	Name      string   `yaml:"name" json:"name"`
	MAC       string   `yaml:"mac" json:"mac"`
	Vlan      string   `yaml:"vlan,omitempty" json:"vlan,omitempty"`
	IP        string   `yaml:"ip" json:"ip"`
	Hostnames []string `yaml:"hostnames" json:"hostnames"`
	Tags      []string `yaml:"tags" json:"tags"`
}

type DnsRecord struct {
	Name    string   `yaml:"name" json:"name"`
	IP      string   `yaml:"ip" json:"ip"`
	Aliases []string `yaml:"aliases" json:"aliases"`
}

// NftablesSetDef defines a mapping from device tags / explicit device IDs to an nftables set.
type NftablesSetDef struct {
	Name        string   `yaml:"name" json:"name"`
	Type        string   `yaml:"type" json:"type"` // "mac" or "ip"
	NftTypeof   string   `yaml:"nft_typeof,omitempty" json:"nft_typeof,omitempty"`
	Tags        []string `yaml:"tags,omitempty" json:"tags,omitempty"`
	ExcludeTags []string `yaml:"exclude_tags,omitempty" json:"exclude_tags,omitempty"`
	Devices     []string `yaml:"devices,omitempty" json:"devices,omitempty"`
	Description string   `yaml:"description,omitempty" json:"description,omitempty"`
}

func (s NftablesSetDef) resolvedType() string {
	t := strings.ToLower(strings.TrimSpace(s.Type))
	if t == "ip" || t == "ipv4" {
		return "ip"
	}
	return "mac"
}

func (s NftablesSetDef) resolvedTypeof() string {
	if strings.TrimSpace(s.NftTypeof) != "" {
		return strings.TrimSpace(s.NftTypeof)
	}
	if s.resolvedType() == "ip" {
		return "ip daddr"
	}
	return "ether saddr"
}

// TagOverride represents a dynamic runtime tag override (e.g. from SQLite overrides or schedules).
type TagOverride struct {
	MAC    string
	IP     string
	Tag    string
	Action string // "add" or "remove"
}

// NftablesSetStatus describes a configured nftables set and its currently resolved elements.
type NftablesSetStatus struct {
	Def      NftablesSetDef `json:"def"`
	Typeof   string         `json:"typeof"`
	Elements []string       `json:"elements"`
}

// ReloadStatus reports the outcome of the most recent config render and service reload.
type ReloadStatus struct {
	DnsmasqOK      bool      `json:"dnsmasq_ok"`
	DnsmasqError   string    `json:"dnsmasq_error,omitempty"`
	NftablesOK     bool      `json:"nftables_ok"`
	NftablesError  string    `json:"nftables_error,omitempty"`
	LastReloadTime time.Time `json:"last_reload_time,omitempty"`
	ConfigError    string    `json:"config_error,omitempty"`
}

type DevicesConfig struct {
	Version      int              `yaml:"version" json:"version"`
	Devices      []Device         `yaml:"devices" json:"devices"`
	DnsRecords   []DnsRecord      `yaml:"dns_records" json:"dns_records"`
	NftablesSets []NftablesSetDef `yaml:"nftables_sets,omitempty" json:"nftables_sets,omitempty"`
}

type Options struct {
	DevicesPath          string
	DnsmasqDhcpHostsPath string
	DnsmasqHostsPath     string
	DnsmasqAddressesPath string
	NftablesSetsPath     string
	NftablesTable        string
	DisableSystemReload  bool
	OverridesProvider    func(devices []Device) []TagOverride
	Bus                  *events.Bus
}
