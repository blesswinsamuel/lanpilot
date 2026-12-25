package networkmgr

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func isWildcardName(name string) bool {
	return strings.HasPrefix(name, "*.")
}

func wildcardDomain(name string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(name), "*."), ".")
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

func validateDnsmasqFiles(dhcpHosts, hosts, addresses []byte) error {
	dnsmasqBin, err := exec.LookPath("dnsmasq")
	if err != nil {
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
