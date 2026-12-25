package networkmgr

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"gopkg.in/yaml.v3"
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

// isWildcardName reports whether a DNS name is a wildcard (e.g. "*.home.bless.win").
func isWildcardName(name string) bool {
	return strings.HasPrefix(name, "*.")
}

// wildcardDomain strips the leading "*." and trailing dot from a wildcard name,
// returning the domain to use in a dnsmasq address=/domain/ip entry.
func wildcardDomain(name string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(name), "*."), ".")
}

type Manager struct {
	mu                  sync.RWMutex
	cfg                 DevicesConfig
	devicesPath         string
	dnsmasqDhcpHosts    string
	dnsmasqHosts        string
	dnsmasqAddresses    string
	nftablesSets        string
	nftablesTable       string
	lastExternalModTime time.Time
	reloadStatus        ReloadStatus
	overridesProvider   func(devices []Device) []TagOverride
	reloadDnsmasqFn     func() error
	validateDnsmasqFn   func(dhcpHosts, hosts, addresses []byte) error
	applyNftablesFn     func(table string, includeNFT, applyScript []byte) error
}

type Options struct {
	DevicesPath          string
	DnsmasqDhcpHostsPath string
	DnsmasqHostsPath     string
	DnsmasqAddressesPath string
	NftablesSetsPath     string
	NftablesTable        string
	DisableSystemReload  bool
}

func NewManager(opts Options) (*Manager, error) {
	devicesPath := opts.DevicesPath
	if devicesPath == "" {
		devicesPath = os.Getenv("DEVICES_CONFIG_PATH")
	}
	if devicesPath == "" {
		devicesPath = "/var/lib/lanpilot/devices.yaml"
	}
	if abs, err := filepath.Abs(devicesPath); err == nil {
		devicesPath = abs
	}

	stateDir := filepath.Dir(devicesPath)
	dhcpHosts := opts.DnsmasqDhcpHostsPath
	if dhcpHosts == "" {
		dhcpHosts = filepath.Join(stateDir, "dnsmasq.dhcp-hosts")
	}
	hosts := opts.DnsmasqHostsPath
	if hosts == "" {
		hosts = filepath.Join(stateDir, "dnsmasq.hosts")
	}
	addresses := opts.DnsmasqAddressesPath
	if addresses == "" {
		addresses = filepath.Join(stateDir, "dnsmasq.addresses")
	}
	nftSets := opts.NftablesSetsPath
	if nftSets == "" {
		nftSets = filepath.Join(stateDir, "nftables-sets.nft")
	}
	nftTable := strings.TrimSpace(opts.NftablesTable)
	if nftTable == "" {
		nftTable = strings.TrimSpace(os.Getenv("NFTABLES_TABLE"))
	}
	if nftTable == "" {
		nftTable = "ip filter"
	}

	m := &Manager{
		devicesPath:      devicesPath,
		dnsmasqDhcpHosts: dhcpHosts,
		dnsmasqHosts:     hosts,
		dnsmasqAddresses: addresses,
		nftablesSets:     nftSets,
		nftablesTable:    nftTable,
		reloadStatus: ReloadStatus{
			DnsmasqOK:  true,
			NftablesOK: true,
		},
		validateDnsmasqFn: validateDnsmasqFiles,
		applyNftablesFn:   validateAndApplyNftables,
	}
	if opts.DisableSystemReload {
		m.validateDnsmasqFn = func(_, _, _ []byte) error { return nil }
		m.reloadDnsmasqFn = func() error { return nil }
		m.applyNftablesFn = func(_ string, _, _ []byte) error { return nil }
	} else {
		m.reloadDnsmasqFn = m.reloadDnsmasq
	}

	if err := m.Load(); err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("failed to load %s: %w", devicesPath, err)
		}
		log.Printf("info: %s does not exist yet; will initialize empty config", devicesPath)
		m.cfg = DevicesConfig{Version: 1}
	} else {
		m.mu.Lock()
		if err := m.renderAndReloadLocked(false); err != nil {
			log.Printf("warn: initial render/reload returned error: %v", err)
		}
		m.mu.Unlock()
	}

	return m, nil
}

// SetOverridesProvider registers a callback returning active runtime tag overrides
// for the given snapshot of configured devices. The callback is invoked while the
// manager lock is held and must not call back into the manager.
func (m *Manager) SetOverridesProvider(fn func(devices []Device) []TagOverride) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.overridesProvider = fn
}

func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	data, err := os.ReadFile(m.devicesPath)
	if err != nil {
		return err
	}

	var cfg DevicesConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		m.reloadStatus.ConfigError = fmt.Sprintf("unmarshal %s: %v", m.devicesPath, err)
		return fmt.Errorf("unmarshal yaml: %w", err)
	}

	m.cfg = cfg
	m.reloadStatus.ConfigError = ""
	if info, err := os.Stat(m.devicesPath); err == nil {
		m.lastExternalModTime = info.ModTime()
	}

	return nil
}

func (m *Manager) SaveAndApply() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.saveAndApplyLocked()
}

// ApplyRuntimeChanges re-renders outputs with the latest runtime overrides and reloads changed services.
func (m *Manager) ApplyRuntimeChanges() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.renderAndReloadLocked(false)
}

// ReloadNow forces validation, re-render, and reload of dnsmasq and nftables.
func (m *Manager) ReloadNow() (ReloadStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	err := m.renderAndReloadLocked(true)
	return m.reloadStatus, err
}

// GetReloadStatus returns the latest reload status snapshot.
func (m *Manager) GetReloadStatus() ReloadStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.reloadStatus
}

func (m *Manager) saveAndApplyLocked() error {
	data, err := yaml.Marshal(m.cfg)
	if err != nil {
		return fmt.Errorf("marshal yaml: %w", err)
	}

	dir := filepath.Dir(m.devicesPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}

	tmpFile := fmt.Sprintf("%s.tmp.%d", m.devicesPath, time.Now().UnixNano())
	if err := os.WriteFile(tmpFile, data, 0644); err != nil {
		return fmt.Errorf("write tmp file: %w", err)
	}
	if err := os.Rename(tmpFile, m.devicesPath); err != nil {
		_ = os.Remove(tmpFile)
		return fmt.Errorf("rename to %s: %w", m.devicesPath, err)
	}

	if info, err := os.Stat(m.devicesPath); err == nil {
		m.lastExternalModTime = info.ModTime()
	}

	return m.renderAndReloadLocked(false)
}

// writeIfChanged writes data to path atomically only if the current contents differ
// and reports whether a write happened.
func writeIfChanged(path string, data []byte) (bool, error) {
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, data) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return false, fmt.Errorf("mkdir for %s: %w", path, err)
	}
	tmpPath := fmt.Sprintf("%s.tmp.%d", path, time.Now().UnixNano())
	if err := os.WriteFile(tmpPath, data, 0644); err != nil {
		return false, fmt.Errorf("write %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return false, fmt.Errorf("rename %s -> %s: %w", tmpPath, path, err)
	}
	return true, nil
}

func (m *Manager) getOverridesLocked() []TagOverride {
	if m.overridesProvider == nil {
		return nil
	}
	devs := make([]Device, len(m.cfg.Devices))
	copy(devs, m.cfg.Devices)
	return m.overridesProvider(devs)
}

func computeEffectiveTags(dev Device, overrides []TagOverride) []string {
	tagSet := make(map[string]bool, len(dev.Tags))
	for _, t := range dev.Tags {
		tt := strings.ToLower(strings.TrimSpace(t))
		if tt != "" {
			tagSet[tt] = true
		}
	}
	devMAC := strings.ToLower(strings.TrimSpace(dev.MAC))
	devIP := strings.TrimSpace(dev.IP)
	for _, ov := range overrides {
		ovTag := strings.ToLower(strings.TrimSpace(ov.Tag))
		if ovTag == "" {
			continue
		}
		ovMAC := strings.ToLower(strings.TrimSpace(ov.MAC))
		ovIP := strings.TrimSpace(ov.IP)
		matched := false
		if ovMAC != "" && devMAC != "" && ovMAC == devMAC {
			matched = true
		} else if ovIP != "" && devIP != "" && ovIP == devIP {
			matched = true
		}
		if !matched {
			continue
		}
		if ov.Action == "remove" {
			delete(tagSet, ovTag)
		} else {
			tagSet[ovTag] = true
		}
	}
	res := make([]string, 0, len(tagSet))
	for t := range tagSet {
		res = append(res, t)
	}
	sort.Strings(res)
	return res
}

func (m *Manager) resolveNftablesSetsLocked(overrides []TagOverride) []NftablesSetStatus {
	defs := m.cfg.NftablesSets
	statuses := make([]NftablesSetStatus, 0, len(defs))

	// Index unconfigured devices mentioned only by runtime overrides (e.g. pausing a dynamic DHCP guest).
	type pseudoDev struct {
		mac  string
		ip   string
		tags map[string]bool
	}
	configuredMACs := make(map[string]bool, len(m.cfg.Devices))
	configuredIPs := make(map[string]bool, len(m.cfg.Devices))
	for _, d := range m.cfg.Devices {
		if d.MAC != "" {
			configuredMACs[strings.ToLower(d.MAC)] = true
		}
		if d.IP != "" {
			configuredIPs[d.IP] = true
		}
	}
	extraByKey := make(map[string]*pseudoDev)
	for _, ov := range overrides {
		ovMAC := strings.ToLower(strings.TrimSpace(ov.MAC))
		ovIP := strings.TrimSpace(ov.IP)
		ovTag := strings.ToLower(strings.TrimSpace(ov.Tag))
		if ovTag == "" || (ovMAC == "" && ovIP == "") {
			continue
		}
		if (ovMAC != "" && configuredMACs[ovMAC]) || (ovIP != "" && configuredIPs[ovIP]) {
			continue
		}
		key := ovMAC
		if key == "" {
			key = ovIP
		}
		pd, ok := extraByKey[key]
		if !ok {
			pd = &pseudoDev{mac: ovMAC, ip: ovIP, tags: make(map[string]bool)}
			extraByKey[key] = pd
		}
		if ov.Action == "remove" {
			delete(pd.tags, ovTag)
		} else {
			pd.tags[ovTag] = true
		}
	}

	matchTags := func(def NftablesSetDef, tags []string) bool {
		if len(def.Tags) == 0 {
			return false
		}
		hasMatch := false
		for _, want := range def.Tags {
			if slices.Contains(tags, strings.ToLower(strings.TrimSpace(want))) {
				hasMatch = true
				break
			}
		}
		if !hasMatch {
			return false
		}
		for _, ex := range def.ExcludeTags {
			if slices.Contains(tags, strings.ToLower(strings.TrimSpace(ex))) {
				return false
			}
		}
		return true
	}

	for _, def := range defs {
		seen := make(map[string]bool)
		var elems []string
		addElem := func(val string) {
			v := strings.ToLower(strings.TrimSpace(val))
			if v == "" || seen[v] {
				return
			}
			seen[v] = true
			elems = append(elems, v)
		}

		setType := def.resolvedType()

		for _, dev := range m.cfg.Devices {
			effTags := computeEffectiveTags(dev, overrides)
			matched := false
			if len(def.Devices) > 0 {
				if slices.Contains(def.Devices, dev.ID) {
					matched = true
				} else {
					for _, h := range dev.Hostnames {
						if slices.Contains(def.Devices, h) {
							matched = true
							break
						}
					}
				}
			}
			if !matched && matchTags(def, effTags) {
				matched = true
			}
			if !matched {
				continue
			}
			if setType == "ip" {
				addElem(dev.IP)
			} else {
				addElem(dev.MAC)
			}
		}

		for _, pd := range extraByKey {
			tags := make([]string, 0, len(pd.tags))
			for t := range pd.tags {
				tags = append(tags, t)
			}
			if !matchTags(def, tags) {
				continue
			}
			if setType == "ip" {
				addElem(pd.ip)
			} else {
				addElem(pd.mac)
			}
		}

		sort.Strings(elems)
		statuses = append(statuses, NftablesSetStatus{
			Def:      def,
			Typeof:   def.resolvedTypeof(),
			Elements: elems,
		})
	}

	return statuses
}

func (m *Manager) renderDnsmasqLocked() (dhcpHosts, hosts, addresses []byte) {
	var dhcpHostsLines []string
	for _, dev := range m.cfg.Devices {
		if dev.MAC == "" || dev.IP == "" {
			continue
		}
		var primaryHostname string
		if len(dev.Hostnames) > 0 {
			primaryHostname = dev.Hostnames[0]
		} else if dev.Name != "" {
			primaryHostname = dev.Name
		}
		var entry string
		if primaryHostname != "" {
			entry = fmt.Sprintf("%s,%s,%s", dev.MAC, dev.IP, primaryHostname)
		} else {
			entry = fmt.Sprintf("%s,%s", dev.MAC, dev.IP)
		}
		if dev.Vlan != "" {
			entry = fmt.Sprintf("tag:%s,%s", dev.Vlan, entry)
		}
		dhcpHostsLines = append(dhcpHostsLines, entry)
	}
	dhcpHosts = []byte(strings.Join(dhcpHostsLines, "\n") + "\n")

	var hostsLines []string
	var addressLines []string
	seenAddresses := map[string]bool{}

	addAddress := func(rawName, ip string) {
		domain := wildcardDomain(rawName)
		if domain == "" {
			return
		}
		line := fmt.Sprintf("address=/%s/%s", domain, ip)
		if seenAddresses[line] {
			log.Printf("warn: duplicate dns address entry %s; ignoring", line)
			return
		}
		seenAddresses[line] = true
		addressLines = append(addressLines, line)
	}

	for _, dev := range m.cfg.Devices {
		if dev.IP == "" {
			continue
		}
		var names []string
		for _, h := range dev.Hostnames {
			if isWildcardName(h) {
				addAddress(h, dev.IP)
				continue
			}
			names = append(names, h)
		}
		if len(names) == 0 && dev.Name != "" && !isWildcardName(dev.Name) {
			names = append(names, dev.Name)
		}
		if len(names) > 0 {
			hostsLines = append(hostsLines, fmt.Sprintf("%s\t%s", dev.IP, strings.Join(names, " ")))
		}
	}
	for _, rec := range m.cfg.DnsRecords {
		if rec.IP == "" {
			continue
		}
		var names []string
		for _, name := range append([]string{rec.Name}, rec.Aliases...) {
			if name == "" {
				continue
			}
			if isWildcardName(name) {
				addAddress(name, rec.IP)
				continue
			}
			names = append(names, name)
		}
		if len(names) > 0 {
			hostsLines = append(hostsLines, fmt.Sprintf("%s\t%s", rec.IP, strings.Join(names, " ")))
		}
	}

	hosts = []byte(strings.Join(hostsLines, "\n") + "\n")
	addresses = []byte(strings.Join(addressLines, "\n") + "\n")
	return dhcpHosts, hosts, addresses
}

func renderNftablesInclude(statuses []NftablesSetStatus) []byte {
	var b strings.Builder
	b.WriteString("# Generated by lanpilot -- DO NOT EDIT DIRECTLY\n\n")
	for _, st := range statuses {
		if len(st.Elements) == 0 {
			fmt.Fprintf(&b, "set %s {\n  typeof %s\n}\n\n", st.Def.Name, st.Typeof)
		} else {
			fmt.Fprintf(&b, "set %s {\n  typeof %s\n  elements = {\n    %s\n  }\n}\n\n",
				st.Def.Name, st.Typeof, strings.Join(st.Elements, ",\n    "))
		}
	}
	return []byte(b.String())
}

func renderNftablesAtomicApply(table string, statuses []NftablesSetStatus) []byte {
	var b strings.Builder
	b.WriteString("# Atomic set update generated by lanpilot\n")
	for _, st := range statuses {
		fmt.Fprintf(&b, "flush set %s %s\n", table, st.Def.Name)
		if len(st.Elements) > 0 {
			fmt.Fprintf(&b, "add element %s %s { %s }\n", table, st.Def.Name, strings.Join(st.Elements, ", "))
		}
	}
	return []byte(b.String())
}

func (m *Manager) renderAndReloadLocked(force bool) error {
	overrides := m.getOverridesLocked()
	dhcpHostsBytes, hostsBytes, addressesBytes := m.renderDnsmasqLocked()
	setStatuses := m.resolveNftablesSetsLocked(overrides)
	setsNFT := renderNftablesInclude(setStatuses)

	var errs []string
	dnsChanged := false
	nftChanged := false

	// Check which files changed
	dhcpChanged := !fileEquals(m.dnsmasqDhcpHosts, dhcpHostsBytes)
	hostsChanged := !fileEquals(m.dnsmasqHosts, hostsBytes)
	addrChanged := !fileEquals(m.dnsmasqAddresses, addressesBytes)
	dnsChanged = dhcpChanged || hostsChanged || addrChanged
	nftChanged = !fileEquals(m.nftablesSets, setsNFT)

	if !dnsChanged && !nftChanged && !force {
		return nil
	}

	m.reloadStatus.LastReloadTime = time.Now()

	// Validate & write dnsmasq files
	if dnsChanged || force {
		if err := m.validateDnsmasqFn(dhcpHostsBytes, hostsBytes, addressesBytes); err != nil {
			m.reloadStatus.DnsmasqOK = false
			m.reloadStatus.DnsmasqError = err.Error()
			errs = append(errs, fmt.Sprintf("dnsmasq validation: %v", err))
		} else {
			if _, err := writeIfChanged(m.dnsmasqDhcpHosts, dhcpHostsBytes); err != nil {
				errs = append(errs, err.Error())
			}
			if _, err := writeIfChanged(m.dnsmasqHosts, hostsBytes); err != nil {
				errs = append(errs, err.Error())
			}
			if _, err := writeIfChanged(m.dnsmasqAddresses, addressesBytes); err != nil {
				errs = append(errs, err.Error())
			}
			if err := m.reloadDnsmasqFn(); err != nil {
				m.reloadStatus.DnsmasqOK = false
				m.reloadStatus.DnsmasqError = err.Error()
				errs = append(errs, fmt.Sprintf("dnsmasq reload: %v", err))
			} else {
				m.reloadStatus.DnsmasqOK = true
				m.reloadStatus.DnsmasqError = ""
			}
		}
	}

	// Validate, write, and atomically apply nftables sets
	if (nftChanged || force) && len(setStatuses) > 0 {
		applyScript := renderNftablesAtomicApply(m.nftablesTable, setStatuses)
		if err := m.applyNftablesFn(m.nftablesTable, setsNFT, applyScript); err != nil {
			m.reloadStatus.NftablesOK = false
			m.reloadStatus.NftablesError = err.Error()
			errs = append(errs, fmt.Sprintf("nftables: %v", err))
		} else {
			m.reloadStatus.NftablesOK = true
			m.reloadStatus.NftablesError = ""
		}
		// Always persist the includable sets file if syntax passes or no nft binary exists
		if _, err := writeIfChanged(m.nftablesSets, setsNFT); err != nil {
			errs = append(errs, err.Error())
		}
	} else if nftChanged || force {
		if _, err := writeIfChanged(m.nftablesSets, setsNFT); err != nil {
			errs = append(errs, err.Error())
		}
		m.reloadStatus.NftablesOK = true
		m.reloadStatus.NftablesError = ""
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func fileEquals(path string, data []byte) bool {
	existing, err := os.ReadFile(path)
	return err == nil && bytes.Equal(existing, data)
}

func validateDnsmasqFiles(dhcpHosts, hosts, addresses []byte) error {
	dnsmasqBin, err := exec.LookPath("dnsmasq")
	if err != nil {
		// dnsmasq not installed in this environment (e.g. dev machine / tests).
		return nil
	}

	tmpDir, err := os.MkdirTemp("", "lanpilot-dnsmasq-check-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	dhcpFile := filepath.Join(tmpDir, "dnsmasq.dhcp-hosts")
	hostsFile := filepath.Join(tmpDir, "dnsmasq.hosts")
	addrFile := filepath.Join(tmpDir, "dnsmasq.addresses")
	if err := os.WriteFile(dhcpFile, dhcpHosts, 0644); err != nil {
		return err
	}
	if err := os.WriteFile(hostsFile, hosts, 0644); err != nil {
		return err
	}
	if err := os.WriteFile(addrFile, addresses, 0644); err != nil {
		return err
	}

	cmd := exec.Command(dnsmasqBin, "--test",
		"--conf-file="+addrFile,
		"--dhcp-hostsfile="+dhcpFile,
		"--addn-hosts="+hostsFile,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func validateAndApplyNftables(table string, includeNFT, applyScript []byte) error {
	nftBin, err := exec.LookPath("nft")
	if err != nil {
		// nft not installed in this environment (e.g. dev machine / tests).
		return nil
	}

	tmpDir, err := os.MkdirTemp("", "lanpilot-nft-check-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	// 1. Validate the includable sets syntax wrapped inside table <family> <table>.
	wrapped := fmt.Sprintf("table %s {\n%s\n}\n", table, string(includeNFT))
	checkFile := filepath.Join(tmpDir, "check-include.nft")
	if err := os.WriteFile(checkFile, []byte(wrapped), 0644); err != nil {
		return err
	}
	if out, err := exec.Command(nftBin, "-c", "-f", checkFile).CombinedOutput(); err != nil {
		return fmt.Errorf("include syntax check failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	// 2. Dry-run and apply the atomic flush/add element script against the live kernel table.
	applyFile := filepath.Join(tmpDir, "apply-sets.nft")
	if err := os.WriteFile(applyFile, applyScript, 0644); err != nil {
		return err
	}
	if out, err := exec.Command(nftBin, "-c", "-f", applyFile).CombinedOutput(); err != nil {
		return fmt.Errorf("dry-run apply failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.Command(nftBin, "-f", applyFile).CombinedOutput(); err != nil {
		return fmt.Errorf("apply failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	log.Printf("info: successfully validated and applied nftables sets to table %s", table)
	return nil
}

func (m *Manager) reloadDnsmasq() error {
	if _, err := exec.LookPath("systemctl"); err == nil {
		out, err := exec.Command("systemctl", "kill", "--kill-who=main", "-s", "HUP", "dnsmasq").CombinedOutput()
		if err == nil {
			log.Printf("info: successfully sent SIGHUP to dnsmasq via systemctl")
			return nil
		}
		if _, pkillErr := exec.LookPath("pkill"); pkillErr == nil {
			pOut, pErr := exec.Command("pkill", "-HUP", "dnsmasq").CombinedOutput()
			if pErr == nil {
				log.Printf("info: successfully sent SIGHUP to dnsmasq via pkill")
				return nil
			}
			return fmt.Errorf("systemctl: %v (%s); pkill: %v (%s)",
				err, strings.TrimSpace(string(out)),
				pErr, strings.TrimSpace(string(pOut)))
		}
		return fmt.Errorf("%v (%s)", err, strings.TrimSpace(string(out)))
	}

	if _, err := exec.LookPath("pkill"); err == nil {
		out, err := exec.Command("pkill", "-HUP", "dnsmasq").CombinedOutput()
		if err == nil {
			log.Printf("info: successfully sent SIGHUP to dnsmasq via pkill")
			return nil
		}
		return fmt.Errorf("%v (%s)", err, strings.TrimSpace(string(out)))
	}

	return nil
}

func (m *Manager) StartWatcher(ctx context.Context) error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create watcher: %w", err)
	}

	dir := filepath.Dir(m.devicesPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}

	if err := watcher.Add(dir); err != nil {
		return fmt.Errorf("watch %s: %w", dir, err)
	}

	go func() {
		defer watcher.Close()
		var debounceTimer *time.Timer
		var debounceMu sync.Mutex

		triggerReload := func() {
			debounceMu.Lock()
			defer debounceMu.Unlock()
			if debounceTimer != nil {
				debounceTimer.Stop()
			}
			debounceTimer = time.AfterFunc(200*time.Millisecond, func() {
				info, err := os.Stat(m.devicesPath)
				if err != nil {
					return
				}
				m.mu.Lock()
				if !info.ModTime().After(m.lastExternalModTime) {
					m.mu.Unlock()
					return
				}
				m.mu.Unlock()

				log.Printf("info: detected change to %s, reloading dnsmasq and nftables...", m.devicesPath)
				if err := m.Load(); err != nil {
					log.Printf("warn: failed reloading %s: %v", m.devicesPath, err)
					return
				}
				m.mu.Lock()
				if err := m.renderAndReloadLocked(false); err != nil {
					log.Printf("warn: reload after external edit failed: %v", err)
				}
				m.mu.Unlock()
			})
		}

		for {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				if filepath.Clean(event.Name) == filepath.Clean(m.devicesPath) {
					if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) != 0 {
						triggerReload()
					}
				}
			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				log.Printf("warn: file watcher error: %v", err)
			}
		}
	}()

	log.Printf("info: file watcher active on %s", m.devicesPath)
	return nil
}

// Validation helpers

func validateDeviceInput(dev Device) error {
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
	return nil
}

func validateDnsRecordInput(rec DnsRecord) error {
	if strings.TrimSpace(rec.Name) == "" {
		return fmt.Errorf("DNS record name is required")
	}
	ip := net.ParseIP(strings.TrimSpace(rec.IP))
	if ip == nil {
		return fmt.Errorf("invalid IP address %q", rec.IP)
	}
	return nil
}

// In-memory CRUD methods

func (m *Manager) GetDevices() []Device {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]Device, len(m.cfg.Devices))
	copy(res, m.cfg.Devices)
	return res
}

func (m *Manager) GetNftablesSets() []NftablesSetDef {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]NftablesSetDef, len(m.cfg.NftablesSets))
	copy(res, m.cfg.NftablesSets)
	return res
}

func (m *Manager) GetNftablesSetStatuses() []NftablesSetStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.resolveNftablesSetsLocked(m.getOverridesLocked())
}

// EffectiveTags returns the device's tags after applying active runtime overrides.
func (m *Manager) EffectiveTags(dev Device) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return computeEffectiveTags(dev, m.getOverridesLocked())
}

func (m *Manager) UpsertDevice(dev Device) error {
	dev.MAC = strings.ToLower(strings.TrimSpace(dev.MAC))
	dev.IP = strings.TrimSpace(dev.IP)
	dev.Name = strings.TrimSpace(dev.Name)
	dev.Vlan = strings.TrimSpace(dev.Vlan)
	if err := validateDeviceInput(dev); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	found := false
	for i, existing := range m.cfg.Devices {
		if existing.ID == dev.ID || (dev.MAC != "" && strings.EqualFold(existing.MAC, dev.MAC) && existing.Vlan == dev.Vlan) {
			m.cfg.Devices[i] = dev
			found = true
			break
		}
	}
	if !found {
		m.cfg.Devices = append(m.cfg.Devices, dev)
	}

	return m.saveAndApplyLocked()
}

func (m *Manager) DeleteDevice(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	idx := -1
	for i, existing := range m.cfg.Devices {
		if existing.ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("device not found: %s", id)
	}

	m.cfg.Devices = append(m.cfg.Devices[:idx], m.cfg.Devices[idx+1:]...)
	return m.saveAndApplyLocked()
}

func (m *Manager) GetDnsRecords() []DnsRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]DnsRecord, len(m.cfg.DnsRecords))
	copy(res, m.cfg.DnsRecords)
	return res
}

func (m *Manager) UpsertDnsRecord(rec DnsRecord) error {
	rec.Name = strings.TrimSpace(rec.Name)
	rec.IP = strings.TrimSpace(rec.IP)
	if err := validateDnsRecordInput(rec); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	found := false
	for i, existing := range m.cfg.DnsRecords {
		if existing.Name == rec.Name {
			m.cfg.DnsRecords[i] = rec
			found = true
			break
		}
	}
	if !found {
		m.cfg.DnsRecords = append(m.cfg.DnsRecords, rec)
	}

	return m.saveAndApplyLocked()
}

func (m *Manager) DeleteDnsRecord(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	idx := -1
	for i, existing := range m.cfg.DnsRecords {
		if existing.Name == name {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("dns record not found: %s", name)
	}

	m.cfg.DnsRecords = append(m.cfg.DnsRecords[:idx], m.cfg.DnsRecords[idx+1:]...)
	return m.saveAndApplyLocked()
}
