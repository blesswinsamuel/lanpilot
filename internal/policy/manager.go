package policy

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/blesswinsamuel/lanpilot/internal/events"
	"gopkg.in/yaml.v3"
)

const defaultCmdTimeout = 10 * time.Second

// RenderedConfig exposes the exact generated files for inspection and debugging.
type RenderedConfig struct {
	DevicesYAML      string
	DnsmasqDhcpHosts string
	DnsmasqHosts     string
	DnsmasqAddresses string
	NftablesSets     string
}

type Manager struct {
	mu                  sync.RWMutex
	reloadMu            sync.Mutex // serializes all mutations and reloads (eliminates TOCTOU)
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
	bus                 *events.Bus

	reloadDnsmasqFn   func() error
	validateDnsmasqFn func(dhcpHosts, hosts, addresses []byte) error
	applyNftablesFn   func(table string, includeNFT, applyScript []byte) error

	hasFileCache  bool
	lastDhcpHosts []byte
	lastHosts     []byte
	lastAddresses []byte
	lastNftSets   []byte
}

// NewManager initializes the policy Manager without flushing nftables before overridesProvider is wired.
func NewManager(opts Options) (*Manager, error) {
	devicesPath := strings.TrimSpace(opts.DevicesPath)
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
		nftTable = "ip filter"
	}
	if err := ValidateNftablesTable(nftTable); err != nil {
		return nil, err
	}

	m := &Manager{
		devicesPath:       devicesPath,
		dnsmasqDhcpHosts:  dhcpHosts,
		dnsmasqHosts:      hosts,
		dnsmasqAddresses:  addresses,
		nftablesSets:      nftSets,
		nftablesTable:     nftTable,
		overridesProvider: opts.OverridesProvider,
		bus:               opts.Bus,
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
		slog.Info("devices config not found yet; initializing empty config", "path", devicesPath)
		m.cfg = DevicesConfig{Version: 1}
	}
	// Note: caller invokes ApplyRuntimeChanges() after wiring overridesProvider (if not passed in Options).
	return m, nil
}

func (m *Manager) SetOverridesProvider(fn func(devices []Device) []TagOverride) {
	m.mu.Lock()
	m.overridesProvider = fn
	m.mu.Unlock()
}

func (m *Manager) SetEventBus(bus *events.Bus) {
	m.mu.Lock()
	m.bus = bus
	m.mu.Unlock()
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

	m.reloadMu.Lock()
	m.hasFileCache = false
	m.reloadMu.Unlock()
	return nil
}

func (m *Manager) ApplyRuntimeChanges() error {
	_, err := m.renderAndReload(false)
	return err
}

func (m *Manager) ReloadNow() (ReloadStatus, error) {
	m.reloadMu.Lock()
	m.hasFileCache = false
	m.reloadMu.Unlock()
	return m.renderAndReload(true)
}

func (m *Manager) GetReloadStatus() ReloadStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.reloadStatus
}

// GetRenderedConfig returns the rendered dnsmasq, nftables, and devices.yaml contents.
func (m *Manager) GetRenderedConfig() RenderedConfig {
	m.mu.RLock()
	cfg := cloneConfig(m.cfg)
	provider := m.overridesProvider
	m.mu.RUnlock()

	var overrides []TagOverride
	if provider != nil {
		overrides = provider(cloneConfig(cfg).Devices)
	}
	dhcpHosts, hosts, addresses := renderDnsmasq(cfg)
	sets := resolveNftablesSets(cfg, overrides)
	nft := renderNftablesInclude(sets)
	yamlBytes, _ := yaml.Marshal(cfg)

	return RenderedConfig{
		DevicesYAML:      string(yamlBytes),
		DnsmasqDhcpHosts: string(dhcpHosts),
		DnsmasqHosts:     string(hosts),
		DnsmasqAddresses: string(addresses),
		NftablesSets:     string(nft),
	}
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
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func writeIfChanged(path string, data []byte) (bool, error) {
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, data) {
		return false, nil
	}
	if err := writeFileAtomic(path, data, 0644); err != nil {
		return false, err
	}
	return true, nil
}

func (m *Manager) backupDevicesFile() {
	if data, err := os.ReadFile(m.devicesPath); err == nil && len(data) > 0 {
		_ = writeFileAtomic(m.devicesPath+".bak", data, 0644)
	}
}

func (m *Manager) emitReloadEvent(status ReloadStatus, errs []string) {
	m.mu.RLock()
	bus := m.bus
	m.mu.RUnlock()
	if bus == nil || len(errs) == 0 {
		return
	}
	bus.Publish(events.Event{
		Timestamp: status.LastReloadTime,
		Kind:      events.KindPolicyReload,
		Severity:  events.SeverityError,
		Title:     "Policy reload failed",
		Message:   strings.Join(errs, "; "),
		Target:    "policy",
	})
}

// mutateAndCommit holds reloadMu across read -> mutate -> validate -> backup -> write -> reload,
// eliminating the TOCTOU lost-update race.
func (m *Manager) mutateAndCommit(mutate func(cfg *DevicesConfig) error) error {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()

	m.mu.RLock()
	candidate := cloneConfig(m.cfg)
	provider := m.overridesProvider
	validateDnsmasqFn := m.validateDnsmasqFn
	reloadDnsmasqFn := m.reloadDnsmasqFn
	applyNftablesFn := m.applyNftablesFn
	nftTable := m.nftablesTable
	m.mu.RUnlock()

	if err := mutate(&candidate); err != nil {
		return err
	}
	if err := validateConfig(candidate); err != nil {
		return err
	}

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
		status := m.reloadStatus
		m.mu.Unlock()
		m.emitReloadEvent(status, []string{"dnsmasq validation: " + err.Error()})
		return fmt.Errorf("dnsmasq validation: %w", err)
	}

	data, err := yaml.Marshal(candidate)
	if err != nil {
		return fmt.Errorf("marshal yaml: %w", err)
	}
	m.backupDevicesFile()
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
	status := m.applyRenderedOutputsLocked(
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
		m.emitReloadEvent(status, errs)
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func (m *Manager) filesMatchLocked(dhcpHosts, hosts, addresses, nftSets []byte) (dnsChanged, nftChanged bool) {
	if !m.hasFileCache {
		d1, err1 := os.ReadFile(m.dnsmasqDhcpHosts)
		d2, err2 := os.ReadFile(m.dnsmasqHosts)
		d3, err3 := os.ReadFile(m.dnsmasqAddresses)
		d4, err4 := os.ReadFile(m.nftablesSets)
		if err1 == nil && err2 == nil && err3 == nil && err4 == nil {
			m.lastDhcpHosts, m.lastHosts, m.lastAddresses, m.lastNftSets = d1, d2, d3, d4
			m.hasFileCache = true
		} else {
			dnsChanged = err1 != nil || !bytes.Equal(d1, dhcpHosts) ||
				err2 != nil || !bytes.Equal(d2, hosts) ||
				err3 != nil || !bytes.Equal(d3, addresses)
			nftChanged = err4 != nil || !bytes.Equal(d4, nftSets)
			return dnsChanged, nftChanged
		}
	}
	dnsChanged = !bytes.Equal(m.lastDhcpHosts, dhcpHosts) ||
		!bytes.Equal(m.lastHosts, hosts) ||
		!bytes.Equal(m.lastAddresses, addresses)
	nftChanged = !bytes.Equal(m.lastNftSets, nftSets)
	return dnsChanged, nftChanged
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

	dnsChanged, nftChanged := m.filesMatchLocked(dhcpHostsBytes, hostsBytes, addressesBytes, setsNFT)
	needsRetry := !prevStatus.DnsmasqOK || !prevStatus.NftablesOK
	if !dnsChanged && !nftChanged && !force && !needsRetry {
		return prevStatus, nil
	}

	var errs []string
	status := m.applyRenderedOutputsLocked(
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
		m.emitReloadEvent(status, errs)
		return status, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return status, nil
}

func (m *Manager) applyRenderedOutputsLocked(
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

	dnsChanged, nftChanged := m.filesMatchLocked(dhcpHostsBytes, hostsBytes, addressesBytes, setsNFT)

	if dnsChanged || force || !status.DnsmasqOK {
		if err := validateDnsmasqFn(dhcpHostsBytes, hostsBytes, addressesBytes); err != nil {
			status.DnsmasqOK = false
			status.DnsmasqError = err.Error()
			*errs = append(*errs, "dnsmasq validation: "+err.Error())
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
					*errs = append(*errs, "dnsmasq reload: "+err.Error())
				} else {
					status.DnsmasqOK = true
					status.DnsmasqError = ""
					m.lastDhcpHosts = bytes.Clone(dhcpHostsBytes)
					m.lastHosts = bytes.Clone(hostsBytes)
					m.lastAddresses = bytes.Clone(addressesBytes)
				}
			}
		}
	}

	if (nftChanged || force || !status.NftablesOK) && len(setStatuses) > 0 {
		applyScript := renderNftablesAtomicApply(nftTable, setStatuses)
		if err := applyNftablesFn(nftTable, setsNFT, applyScript); err != nil {
			status.NftablesOK = false
			status.NftablesError = err.Error()
			*errs = append(*errs, "nftables: "+err.Error())
		} else if _, err := writeIfChanged(m.nftablesSets, setsNFT); err != nil {
			status.NftablesOK = false
			status.NftablesError = err.Error()
			*errs = append(*errs, err.Error())
		} else {
			status.NftablesOK = true
			status.NftablesError = ""
			m.lastNftSets = bytes.Clone(setsNFT)
		}
	} else if nftChanged || force || !status.NftablesOK {
		if _, err := writeIfChanged(m.nftablesSets, setsNFT); err != nil {
			status.NftablesOK = false
			status.NftablesError = err.Error()
			*errs = append(*errs, err.Error())
		} else {
			status.NftablesOK = true
			status.NftablesError = ""
			m.lastNftSets = bytes.Clone(setsNFT)
		}
	}

	m.hasFileCache = status.DnsmasqOK && status.NftablesOK
	return status
}

// CRUD helpers

func (m *Manager) GetDevices() []Device {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Device, len(m.cfg.Devices))
	for i, d := range m.cfg.Devices {
		out[i] = cloneDevice(d)
	}
	return out
}

func (m *Manager) GetNftablesSets() []NftablesSetDef {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]NftablesSetDef, len(m.cfg.NftablesSets))
	for i, s := range m.cfg.NftablesSets {
		out[i] = cloneNftSetDef(s)
	}
	return out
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

func (m *Manager) UpsertDeviceByID(originalID string, dev Device) error {
	dev.MAC = strings.ToLower(strings.TrimSpace(dev.MAC))
	dev.IP = strings.TrimSpace(dev.IP)
	dev.Name = strings.TrimSpace(dev.Name)
	dev.Vlan = strings.TrimSpace(dev.Vlan)
	originalID = strings.TrimSpace(originalID)
	if err := validateDeviceInput(dev); err != nil {
		return err
	}
	return m.mutateAndCommit(func(cfg *DevicesConfig) error {
		for i, existing := range cfg.Devices {
			if (originalID != "" && existing.ID == originalID) ||
				existing.ID == dev.ID ||
				(dev.MAC != "" && strings.EqualFold(existing.MAC, dev.MAC) && existing.Vlan == dev.Vlan) {
				cfg.Devices[i] = cloneDevice(dev)
				return nil
			}
		}
		cfg.Devices = append(cfg.Devices, cloneDevice(dev))
		return nil
	})
}

func (m *Manager) DeleteDevice(id string) error {
	return m.mutateAndCommit(func(cfg *DevicesConfig) error {
		for i, existing := range cfg.Devices {
			if existing.ID == id {
				cfg.Devices = append(cfg.Devices[:i], cfg.Devices[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("device not found: %s", id)
	})
}

func (m *Manager) GetDnsRecords() []DnsRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]DnsRecord, len(m.cfg.DnsRecords))
	for i, r := range m.cfg.DnsRecords {
		out[i] = cloneDnsRecord(r)
	}
	return out
}

func (m *Manager) UpsertDnsRecordByName(originalName string, rec DnsRecord) error {
	rec.Name = strings.TrimSpace(rec.Name)
	rec.IP = strings.TrimSpace(rec.IP)
	originalName = strings.TrimSpace(originalName)
	if err := validateDnsRecordInput(rec); err != nil {
		return err
	}
	return m.mutateAndCommit(func(cfg *DevicesConfig) error {
		for i, existing := range cfg.DnsRecords {
			if (originalName != "" && existing.Name == originalName) || existing.Name == rec.Name {
				cfg.DnsRecords[i] = cloneDnsRecord(rec)
				return nil
			}
		}
		cfg.DnsRecords = append(cfg.DnsRecords, cloneDnsRecord(rec))
		return nil
	})
}

func (m *Manager) DeleteDnsRecord(name string) error {
	return m.mutateAndCommit(func(cfg *DevicesConfig) error {
		for i, existing := range cfg.DnsRecords {
			if existing.Name == name {
				cfg.DnsRecords = append(cfg.DnsRecords[:i], cfg.DnsRecords[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("dns record not found: %s", name)
	})
}
