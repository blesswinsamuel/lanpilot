package lanpilot

import (
	"bufio"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ArpCollector struct {
	filename string

	mu       sync.Mutex
	cacheTTL time.Duration
	lastRead time.Time
	cached   []ArpDeviceEntry
}

func NewArpCollector(filename string) *ArpCollector {
	return &ArpCollector{
		filename: filename,
	}
}

// SetCacheTTL enables caching of parsed ARP entries for ttl (0 disables caching).
func (collector *ArpCollector) SetCacheTTL(ttl time.Duration) {
	collector.mu.Lock()
	collector.cacheTTL = ttl
	collector.lastRead = time.Time{}
	collector.mu.Unlock()
}

type ArpDeviceEntry struct {
	IPAddr  string
	HWAddr  string
	Device  string
	Flag    int64
	IsValid bool
}

func (collector *ArpCollector) GetDevices() []ArpDeviceEntry {
	collector.mu.Lock()
	defer collector.mu.Unlock()

	if collector.cacheTTL > 0 && !collector.lastRead.IsZero() && time.Since(collector.lastRead) < collector.cacheTTL {
		return slices.Clone(collector.cached)
	}

	file, err := os.Open(collector.filename)
	if err != nil {
		log.Printf("warn: failed opening ARP table %s: %v", collector.filename, err)
		return nil
	}
	defer file.Close()

	var devices []ArpDeviceEntry
	scanner := bufio.NewScanner(file)
	firstLine := true

	for scanner.Scan() {
		if firstLine {
			firstLine = false
			continue
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) != 6 {
			continue
		}

		hwAddr := strings.ToLower(fields[3])
		if hwAddr == "00:00:00:00:00:00" {
			continue
		}

		ipAddr := fields[0]
		flag, err := strconv.ParseInt(fields[2], 0, 0)
		if err != nil {
			log.Printf("warn: error parsing ARP flag %q for %s: %v", fields[2], ipAddr, err)
			continue
		}
		devices = append(devices, ArpDeviceEntry{
			IPAddr:  ipAddr,
			HWAddr:  hwAddr,
			Device:  fields[5],
			Flag:    flag,
			IsValid: (flag & 0x2) != 0,
		})
	}
	if err := scanner.Err(); err != nil {
		log.Printf("warn: error scanning ARP table %s: %v", collector.filename, err)
	}

	if collector.cacheTTL > 0 {
		collector.cached = devices
		collector.lastRead = time.Now()
		return slices.Clone(devices)
	}
	return devices
}
