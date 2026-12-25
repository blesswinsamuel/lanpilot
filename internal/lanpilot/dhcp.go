package lanpilot

import (
	"bufio"
	"io"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DHCPLease represents a single lease parsed from a dnsmasq lease file.
type DHCPLease struct {
	IPAddr        string
	MACAddr       string
	Hostname      string
	ClientID      string
	ValidLifetime time.Duration
	Expire        time.Time
	SubnetID      int64
	State         int64
}

// DHCPLeaseReader reads DHCP leases from disk.
type DHCPLeaseReader interface {
	GetLeases() ([]DHCPLease, error)
	GetLeasesMap() (byIP map[string]DHCPLease, byMAC map[string]DHCPLease, err error)
}

// DHCPLeaseManager implements DHCPLeaseReader for dnsmasq lease files.
type DHCPLeaseManager struct {
	filePath string
	mu       sync.RWMutex
	lastMod  time.Time
	lastSize int64
	cached   []DHCPLease
}

// NewDHCPLeaseReader creates a new dnsmasq DHCPLeaseReader.
// If filePath is empty, it checks common dnsmasq default paths.
func NewDHCPLeaseReader(filePath string) *DHCPLeaseManager {
	if filePath == "" {
		candidates := []string{
			"/var/lib/dnsmasq/leases",
			"/var/lib/misc/dnsmasq.leases",
			"/tmp/dhcp.leases",
		}
		for _, c := range candidates {
			if _, err := os.Stat(c); err == nil {
				filePath = c
				break
			}
		}
	}

	return &DHCPLeaseManager{
		filePath: filePath,
	}
}

// GetLeases returns all active dnsmasq DHCP leases.
func (m *DHCPLeaseManager) GetLeases() ([]DHCPLease, error) {
	if m.filePath == "" {
		return nil, nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	f, err := os.Open(m.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		log.Printf("warn: failed opening dhcp lease file %s: %v", m.filePath, err)
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if m.cached != nil && !info.ModTime().After(m.lastMod) && info.Size() == m.lastSize {
		cached := make([]DHCPLease, len(m.cached))
		copy(cached, m.cached)
		return cached, nil
	}

	leases, err := parseDnsmasqLeases(f)
	if err != nil {
		log.Printf("warn: failed parsing dhcp lease file %s: %v", m.filePath, err)
		return nil, err
	}

	m.lastMod = info.ModTime()
	m.lastSize = info.Size()
	m.cached = leases
	res := make([]DHCPLease, len(leases))
	copy(res, leases)
	return res, nil
}

// GetLeasesMap returns active leases indexed by IP and normalized MAC.
func (m *DHCPLeaseManager) GetLeasesMap() (map[string]DHCPLease, map[string]DHCPLease, error) {
	leases, err := m.GetLeases()
	if err != nil {
		return nil, nil, err
	}

	byIP := make(map[string]DHCPLease, len(leases))
	byMAC := make(map[string]DHCPLease, len(leases))

	for _, l := range leases {
		if l.IPAddr != "" {
			byIP[l.IPAddr] = l
		}
		if l.MACAddr != "" {
			byMAC[strings.ToLower(l.MACAddr)] = l
		}
	}

	return byIP, byMAC, nil
}

// parseDnsmasqLeases parses dnsmasq lease format:
// <expire_unix> <mac> <ip> <hostname> <client_id>
func parseDnsmasqLeases(r io.Reader) ([]DHCPLease, error) {
	scanner := bufio.NewScanner(r)
	var leases []DHCPLease
	now := time.Now()

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}

		expUnix, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			continue
		}
		var expireTime time.Time
		if expUnix > 0 {
			expireTime = time.Unix(expUnix, 0)
			if expireTime.Before(now.Add(-10 * time.Minute)) {
				continue
			}
		}

		hw, err := net.ParseMAC(strings.TrimSpace(fields[1]))
		if err != nil {
			continue
		}
		hwStr := strings.ToLower(hw.String())
		ipStr := fields[2]
		if net.ParseIP(ipStr) == nil {
			continue
		}

		hostname := fields[3]
		if hostname == "*" {
			hostname = ""
		} else {
			hostname = strings.TrimSuffix(hostname, ".")
		}

		clientID := ""
		if len(fields) >= 5 && fields[4] != "*" {
			clientID = fields[4]
		}

		leases = append(leases, DHCPLease{
			IPAddr:   ipStr,
			MACAddr:  hwStr,
			Hostname: hostname,
			ClientID: clientID,
			Expire:   expireTime,
			State:    0,
		})
	}

	return leases, scanner.Err()
}
