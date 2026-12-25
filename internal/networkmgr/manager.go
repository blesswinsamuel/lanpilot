package networkmgr

import (
	"bytes"
	"context"
	"fmt"
	"log"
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

const defaultCmdTimeout = 10 * time.Second

type Manager struct {
	mu                  sync.RWMutex
	reloadMu            sync.Mutex
	cfg                 DevicesConfig
	devicesPath         string
	dnsmasqDhcpHosts    string
	dnsmasqHosts        string
	dnsmasqAddresses    string
	nftablesSets        string
	nftablesTable       string
	lastExternalModTime time.Time
	lastExternalSize    int64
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
	if err := ValidateNftablesTable(nftTable); err != nil {
		return nil, err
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
		if err := m.ApplyRuntimeChanges(); err != nil {
			log.Printf("warn: initial render/reload returned error: %v", err)
		}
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
	data, err := os.ReadFile(m.devicesPath)
	if err != nil {
		return err
	}

	var cfg DevicesConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		m.mu.Lock()
		m.reloadStatus.ConfigError = fmt.Sprintf("unmarshal %s: %v", m.devicesPath, err)
		m.mu.Unlock()
		return fmt.Errorf("unmarshal yaml: %w", err)
	}

	if err := validateConfig(cfg); err != nil {
		m.mu.Lock()
		m.reloadStatus.ConfigError = fmt.Sprintf("validate %s: %v", m.devicesPath, err)
		m.mu.Unlock()
		return fmt.Errorf("validate config: %w", err)
	}

	m.mu.Lock()
	m.cfg = cfg
	m.reloadStatus.ConfigError = ""
	if info, err := os.Stat(m.devicesPath); err == nil {
		m.lastExternalModTime = info.ModTime()
		m.lastExternalSize = info.Size()
	}
	m.mu.Unlock()

	return nil
}

func (m *Manager) SaveAndApply() error {
	m.mu.RLock()
	candidate := cloneConfig(m.cfg)
	m.mu.RUnlock()
	return m.commitCandidate(candidate)
}

// ApplyRuntimeChanges re-renders outputs with the latest runtime overrides and reloads changed services.
func (m *Manager) ApplyRuntimeChanges() error {
	_, err := m.renderAndReload(false)
	return err
}

// ReloadNow forces validation, re-render, and reload of dnsmasq and nftables.
func (m *Manager) ReloadNow() (ReloadStatus, error) {
	return m.renderAndReload(true)
}

// GetReloadStatus returns the latest reload status snapshot.
func (m *Manager) GetReloadStatus() ReloadStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.reloadStatus
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp.*")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", path, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", tmpPath, err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod %s: %w", tmpPath, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync %s: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename %s -> %s: %w", tmpPath, path, err)
	}
	cleanup = false

	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// writeIfChanged writes data to path atomically only if the current contents differ
// and reports whether a write happened.
func writeIfChanged(path string, data []byte) (bool, error) {
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, data) {
		return false, nil
	}
	if err := writeFileAtomic(path, data, 0644); err != nil {
		return false, err
	}
	return true, nil
}

// commitCandidate validates and renders a candidate config, writes devices.yaml only
// after dnsmasq validation succeeds, then commits m.cfg and applies outputs.
func (m *Manager) commitCandidate(candidate DevicesConfig) error {
	if err := validateConfig(candidate); err != nil {
		return err
	}

	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()

	m.mu.RLock()
	provider := m.overridesProvider
	validateDnsmasqFn := m.validateDnsmasqFn
	reloadDnsmasqFn := m.reloadDnsmasqFn
	applyNftablesFn := m.applyNftablesFn
	nftTable := m.nftablesTable
	m.mu.RUnlock()

	var overrides []TagOverride
	if provider != nil {
		overrides = provider(cloneConfig(candidate).Devices)
	}

	dhcpHostsBytes, hostsBytes, addressesBytes := renderDnsmasq(candidate)
	setStatuses := resolveNftablesSets(candidate, overrides)
	setsNFT := renderNftablesInclude(setStatuses)

	if err := validateDnsmasqFn(dhcpHostsBytes, hostsBytes, addressesBytes); err != nil {
		m.mu.Lock()
		m.reloadStatus.DnsmasqOK = false
		m.reloadStatus.DnsmasqError = err.Error()
		m.reloadStatus.LastReloadTime = time.Now()
		m.mu.Unlock()
		return fmt.Errorf("dnsmasq validation: %w", err)
	}

	data, err := yaml.Marshal(candidate)
	if err != nil {
		return fmt.Errorf("marshal yaml: %w", err)
	}
	if err := writeFileAtomic(m.devicesPath, data, 0644); err != nil {
		return err
	}

	m.mu.Lock()
	m.cfg = candidate
	m.reloadStatus.ConfigError = ""
	if info, err := os.Stat(m.devicesPath); err == nil {
		m.lastExternalModTime = info.ModTime()
		m.lastExternalSize = info.Size()
	}
	m.mu.Unlock()

	var errs []string
	status := m.applyRenderedOutputs(
		dhcpHostsBytes, hostsBytes, addressesBytes,
		setStatuses, setsNFT, nftTable,
		true,
		validateDnsmasqFn, reloadDnsmasqFn, applyNftablesFn,
		&errs,
	)
	m.mu.Lock()
	m.reloadStatus = status
	m.mu.Unlock()

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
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

func resolveNftablesSets(cfg DevicesConfig, overrides []TagOverride) []NftablesSetStatus {
	defs := cfg.NftablesSets
	statuses := make([]NftablesSetStatus, 0, len(defs))

	type pseudoDev struct {
		mac  string
		ip   string
		tags map[string]bool
	}
	configuredMACs := make(map[string]bool, len(cfg.Devices))
	configuredIPs := make(map[string]bool, len(cfg.Devices))
	for _, d := range cfg.Devices {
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
		setType := def.resolvedType()
		addElem := func(val string) {
			v, ok := sanitizeNftElement(setType, val)
			if !ok || seen[v] {
				return
			}
			seen[v] = true
			elems = append(elems, v)
		}

		for _, dev := range cfg.Devices {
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
			Def:      cloneNftSetDef(def),
			Typeof:   def.resolvedTypeof(),
			Elements: elems,
		})
	}

	return statuses
}

func joinLines(lines []string) []byte {
	if len(lines) == 0 {
		return nil
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func renderDnsmasq(cfg DevicesConfig) (dhcpHosts, hosts, addresses []byte) {
	var dhcpHostsLines []string
	for _, dev := range cfg.Devices {
		if dev.MAC == "" || dev.IP == "" {
			continue
		}
		var primaryHostname string
		if len(dev.Hostnames) > 0 {
			primaryHostname = dev.Hostnames[0]
		} else if dev.Name != "" && !strings.ContainsAny(dev.Name, " \t") {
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
	dhcpHosts = joinLines(dhcpHostsLines)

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

	for _, dev := range cfg.Devices {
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
		if len(names) == 0 && dev.Name != "" && !isWildcardName(dev.Name) && !strings.ContainsAny(dev.Name, " \t") {
			names = append(names, dev.Name)
		}
		if len(names) > 0 {
			hostsLines = append(hostsLines, fmt.Sprintf("%s\t%s", dev.IP, strings.Join(names, " ")))
		}
	}
	for _, rec := range cfg.DnsRecords {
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

	hosts = joinLines(hostsLines)
	addresses = joinLines(addressLines)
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

func (m *Manager) renderAndReload(force bool) (ReloadStatus, error) {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()

	m.mu.RLock()
	cfg := cloneConfig(m.cfg)
	prevStatus := m.reloadStatus
	provider := m.overridesProvider
	validateDnsmasqFn := m.validateDnsmasqFn
	reloadDnsmasqFn := m.reloadDnsmasqFn
	applyNftablesFn := m.applyNftablesFn
	nftTable := m.nftablesTable
	m.mu.RUnlock()

	var overrides []TagOverride
	if provider != nil {
		overrides = provider(cloneConfig(cfg).Devices)
	}

	dhcpHostsBytes, hostsBytes, addressesBytes := renderDnsmasq(cfg)
	setStatuses := resolveNftablesSets(cfg, overrides)
	setsNFT := renderNftablesInclude(setStatuses)

	dnsChanged := !fileEquals(m.dnsmasqDhcpHosts, dhcpHostsBytes) ||
		!fileEquals(m.dnsmasqHosts, hostsBytes) ||
		!fileEquals(m.dnsmasqAddresses, addressesBytes)
	nftChanged := !fileEquals(m.nftablesSets, setsNFT)

	needsRetry := !prevStatus.DnsmasqOK || !prevStatus.NftablesOK
	if !dnsChanged && !nftChanged && !force && !needsRetry {
		return prevStatus, nil
	}

	var errs []string
	status := m.applyRenderedOutputs(
		dhcpHostsBytes, hostsBytes, addressesBytes,
		setStatuses, setsNFT, nftTable,
		force || needsRetry,
		validateDnsmasqFn, reloadDnsmasqFn, applyNftablesFn,
		&errs,
	)

	m.mu.Lock()
	m.reloadStatus = status
	m.mu.Unlock()

	if len(errs) > 0 {
		return status, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return status, nil
}

func (m *Manager) applyRenderedOutputs(
	dhcpHostsBytes, hostsBytes, addressesBytes []byte,
	setStatuses []NftablesSetStatus,
	setsNFT []byte,
	nftTable string,
	force bool,
	validateDnsmasqFn func(dhcpHosts, hosts, addresses []byte) error,
	reloadDnsmasqFn func() error,
	applyNftablesFn func(table string, includeNFT, applyScript []byte) error,
	errs *[]string,
) ReloadStatus {
	m.mu.RLock()
	status := m.reloadStatus
	m.mu.RUnlock()
	status.LastReloadTime = time.Now()

	dnsChanged := !fileEquals(m.dnsmasqDhcpHosts, dhcpHostsBytes) ||
		!fileEquals(m.dnsmasqHosts, hostsBytes) ||
		!fileEquals(m.dnsmasqAddresses, addressesBytes)
	nftChanged := !fileEquals(m.nftablesSets, setsNFT)

	if dnsChanged || force || !status.DnsmasqOK {
		if err := validateDnsmasqFn(dhcpHostsBytes, hostsBytes, addressesBytes); err != nil {
			status.DnsmasqOK = false
			status.DnsmasqError = err.Error()
			*errs = append(*errs, fmt.Sprintf("dnsmasq validation: %v", err))
		} else {
			writeOK := true
			for _, f := range []struct {
				path string
				data []byte
			}{
				{m.dnsmasqDhcpHosts, dhcpHostsBytes},
				{m.dnsmasqHosts, hostsBytes},
				{m.dnsmasqAddresses, addressesBytes},
			} {
				if _, err := writeIfChanged(f.path, f.data); err != nil {
					status.DnsmasqOK = false
					status.DnsmasqError = err.Error()
					*errs = append(*errs, err.Error())
					writeOK = false
				}
			}
			if writeOK {
				if err := reloadDnsmasqFn(); err != nil {
					status.DnsmasqOK = false
					status.DnsmasqError = err.Error()
					*errs = append(*errs, fmt.Sprintf("dnsmasq reload: %v", err))
				} else {
					status.DnsmasqOK = true
					status.DnsmasqError = ""
				}
			}
		}
	}

	if (nftChanged || force || !status.NftablesOK) && len(setStatuses) > 0 {
		applyScript := renderNftablesAtomicApply(nftTable, setStatuses)
		if err := applyNftablesFn(nftTable, setsNFT, applyScript); err != nil {
			status.NftablesOK = false
			status.NftablesError = err.Error()
			*errs = append(*errs, fmt.Sprintf("nftables: %v", err))
		} else if _, err := writeIfChanged(m.nftablesSets, setsNFT); err != nil {
			status.NftablesOK = false
			status.NftablesError = err.Error()
			*errs = append(*errs, err.Error())
		} else {
			status.NftablesOK = true
			status.NftablesError = ""
		}
	} else if nftChanged || force || !status.NftablesOK {
		if _, err := writeIfChanged(m.nftablesSets, setsNFT); err != nil {
			status.NftablesOK = false
			status.NftablesError = err.Error()
			*errs = append(*errs, err.Error())
		} else {
			status.NftablesOK = true
			status.NftablesError = ""
		}
	}

	return status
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

	ctx, cancel := context.WithTimeout(context.Background(), defaultCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, dnsmasqBin, "--test",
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
	if err := ValidateNftablesTable(table); err != nil {
		return err
	}
	nftBin, err := exec.LookPath("nft")
	if err != nil {
		return nil
	}

	tmpDir, err := os.MkdirTemp("", "lanpilot-nft-check-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	ctx, cancel := context.WithTimeout(context.Background(), defaultCmdTimeout)
	defer cancel()

	wrapped := fmt.Sprintf("table %s {\n%s\n}\n", table, string(includeNFT))
	checkFile := filepath.Join(tmpDir, "check-include.nft")
	if err := os.WriteFile(checkFile, []byte(wrapped), 0644); err != nil {
		return err
	}
	if out, err := exec.CommandContext(ctx, nftBin, "-c", "-f", checkFile).CombinedOutput(); err != nil {
		return fmt.Errorf("include syntax check failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	applyFile := filepath.Join(tmpDir, "apply-sets.nft")
	if err := os.WriteFile(applyFile, applyScript, 0644); err != nil {
		return err
	}
	if out, err := exec.CommandContext(ctx, nftBin, "-c", "-f", applyFile).CombinedOutput(); err != nil {
		return fmt.Errorf("dry-run apply failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.CommandContext(ctx, nftBin, "-f", applyFile).CombinedOutput(); err != nil {
		return fmt.Errorf("apply failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	log.Printf("info: successfully validated and applied nftables sets to table %s", table)
	return nil
}

func (m *Manager) reloadDnsmasq() error {
	ctx, cancel := context.WithTimeout(context.Background(), defaultCmdTimeout)
	defer cancel()

	if _, err := exec.LookPath("systemctl"); err == nil {
		out, err := exec.CommandContext(ctx, "systemctl", "kill", "--kill-who=main", "-s", "HUP", "dnsmasq").CombinedOutput()
		if err == nil {
			log.Printf("info: successfully sent SIGHUP to dnsmasq via systemctl")
			return nil
		}
		if _, pkillErr := exec.LookPath("pkill"); pkillErr == nil {
			pOut, pErr := exec.CommandContext(ctx, "pkill", "-x", "-HUP", "dnsmasq").CombinedOutput()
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
		out, err := exec.CommandContext(ctx, "pkill", "-x", "-HUP", "dnsmasq").CombinedOutput()
		if err == nil {
			log.Printf("info: successfully sent SIGHUP to dnsmasq via pkill")
			return nil
		}
		return fmt.Errorf("%v (%s)", err, strings.TrimSpace(string(out)))
	}

	return fmt.Errorf("neither systemctl nor pkill found to reload dnsmasq")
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
		defer func() {
			debounceMu.Lock()
			if debounceTimer != nil {
				debounceTimer.Stop()
			}
			debounceMu.Unlock()
		}()

		triggerReload := func() {
			debounceMu.Lock()
			defer debounceMu.Unlock()
			if debounceTimer != nil {
				debounceTimer.Stop()
			}
			debounceTimer = time.AfterFunc(200*time.Millisecond, func() {
				if ctx.Err() != nil {
					return
				}
				info, err := os.Stat(m.devicesPath)
				if err != nil {
					return
				}
				m.mu.RLock()
				unchanged := !info.ModTime().After(m.lastExternalModTime) && info.Size() == m.lastExternalSize
				m.mu.RUnlock()
				if unchanged {
					return
				}

				log.Printf("info: detected change to %s, reloading dnsmasq and nftables...", m.devicesPath)
				if err := m.Load(); err != nil {
					log.Printf("warn: failed reloading %s: %v", m.devicesPath, err)
					return
				}
				if err := m.ApplyRuntimeChanges(); err != nil {
					log.Printf("warn: reload after external edit failed: %v", err)
				}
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

// In-memory CRUD methods

func (m *Manager) GetDevices() []Device {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]Device, len(m.cfg.Devices))
	for i, d := range m.cfg.Devices {
		res[i] = cloneDevice(d)
	}
	return res
}

func (m *Manager) GetNftablesSets() []NftablesSetDef {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]NftablesSetDef, len(m.cfg.NftablesSets))
	for i, s := range m.cfg.NftablesSets {
		res[i] = cloneNftSetDef(s)
	}
	return res
}

func (m *Manager) GetNftablesSetStatuses() []NftablesSetStatus {
	m.mu.RLock()
	cfg := cloneConfig(m.cfg)
	provider := m.overridesProvider
	m.mu.RUnlock()
	var overrides []TagOverride
	if provider != nil {
		overrides = provider(cloneConfig(cfg).Devices)
	}
	return resolveNftablesSets(cfg, overrides)
}

// EffectiveTags returns the device's tags after applying active runtime overrides.
func (m *Manager) EffectiveTags(dev Device) []string {
	m.mu.RLock()
	cfg := cloneConfig(m.cfg)
	provider := m.overridesProvider
	m.mu.RUnlock()
	var overrides []TagOverride
	if provider != nil {
		overrides = provider(cfg.Devices)
	}
	return computeEffectiveTags(dev, overrides)
}

func (m *Manager) UpsertDevice(dev Device) error {
	dev.MAC = strings.ToLower(strings.TrimSpace(dev.MAC))
	dev.IP = strings.TrimSpace(dev.IP)
	dev.Name = strings.TrimSpace(dev.Name)
	dev.Vlan = strings.TrimSpace(dev.Vlan)
	if err := validateDeviceInput(dev); err != nil {
		return err
	}

	m.mu.RLock()
	candidate := cloneConfig(m.cfg)
	m.mu.RUnlock()

	found := false
	for i, existing := range candidate.Devices {
		if existing.ID == dev.ID || (dev.MAC != "" && strings.EqualFold(existing.MAC, dev.MAC) && existing.Vlan == dev.Vlan) {
			candidate.Devices[i] = cloneDevice(dev)
			found = true
			break
		}
	}
	if !found {
		candidate.Devices = append(candidate.Devices, cloneDevice(dev))
	}

	return m.commitCandidate(candidate)
}

func (m *Manager) DeleteDevice(id string) error {
	m.mu.RLock()
	candidate := cloneConfig(m.cfg)
	m.mu.RUnlock()

	idx := -1
	for i, existing := range candidate.Devices {
		if existing.ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("device not found: %s", id)
	}

	candidate.Devices = append(candidate.Devices[:idx], candidate.Devices[idx+1:]...)
	return m.commitCandidate(candidate)
}

func (m *Manager) GetDnsRecords() []DnsRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]DnsRecord, len(m.cfg.DnsRecords))
	for i, r := range m.cfg.DnsRecords {
		res[i] = cloneDnsRecord(r)
	}
	return res
}

func (m *Manager) UpsertDnsRecord(rec DnsRecord) error {
	rec.Name = strings.TrimSpace(rec.Name)
	rec.IP = strings.TrimSpace(rec.IP)
	if err := validateDnsRecordInput(rec); err != nil {
		return err
	}

	m.mu.RLock()
	candidate := cloneConfig(m.cfg)
	m.mu.RUnlock()

	found := false
	for i, existing := range candidate.DnsRecords {
		if existing.Name == rec.Name {
			candidate.DnsRecords[i] = cloneDnsRecord(rec)
			found = true
			break
		}
	}
	if !found {
		candidate.DnsRecords = append(candidate.DnsRecords, cloneDnsRecord(rec))
	}

	return m.commitCandidate(candidate)
}

func (m *Manager) DeleteDnsRecord(name string) error {
	m.mu.RLock()
	candidate := cloneConfig(m.cfg)
	m.mu.RUnlock()

	idx := -1
	for i, existing := range candidate.DnsRecords {
		if existing.Name == name {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("dns record not found: %s", name)
	}

	candidate.DnsRecords = append(candidate.DnsRecords[:idx], candidate.DnsRecords[idx+1:]...)
	return m.commitCandidate(candidate)
}
