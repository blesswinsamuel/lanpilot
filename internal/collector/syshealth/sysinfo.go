package syshealth

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sync/singleflight"
)

type cachedSysHealth struct {
	expiry time.Time
	data   SystemHealth
}

var (
	sysHealthMu    sync.RWMutex
	sysHealthCache = map[string]cachedSysHealth{}
	sysHealthSF    singleflight.Group
)

// ReadSystemHealthCached returns cached router health for ttl, deduplicating concurrent reads via singleflight.
func ReadSystemHealthCached(diskPath string, ttl time.Duration) SystemHealth {
	if ttl <= 0 {
		return ReadSystemHealth(diskPath)
	}
	key := diskPath
	if key == "" {
		key = "/"
	}
	now := time.Now()
	sysHealthMu.RLock()
	if c, ok := sysHealthCache[key]; ok && now.Before(c.expiry) {
		h := c.data
		h.Interfaces = slices.Clone(h.Interfaces)
		sysHealthMu.RUnlock()
		return h
	}
	sysHealthMu.RUnlock()

	res, _, _ := sysHealthSF.Do(key, func() (any, error) {
		now := time.Now()
		sysHealthMu.RLock()
		if c, ok := sysHealthCache[key]; ok && now.Before(c.expiry) {
			h := c.data
			h.Interfaces = slices.Clone(h.Interfaces)
			sysHealthMu.RUnlock()
			return h, nil
		}
		sysHealthMu.RUnlock()

		h := ReadSystemHealth(key)
		sysHealthMu.Lock()
		sysHealthCache[key] = cachedSysHealth{expiry: time.Now().Add(ttl), data: h}
		sysHealthMu.Unlock()

		out := h
		out.Interfaces = slices.Clone(out.Interfaces)
		return out, nil
	})
	return res.(SystemHealth)
}

// InterfaceStatus reports basic link state for a Linux network interface.
type InterfaceStatus struct {
	Name      string `json:"name"`
	OperState string `json:"oper_state"`
	SpeedMbps int64  `json:"speed_mbps"`
	MAC       string `json:"mac"`
}

// SystemHealth holds lightweight router resource metrics.
type SystemHealth struct {
	Load1         float64           `json:"load_1"`
	Load5         float64           `json:"load_5"`
	Load15        float64           `json:"load_15"`
	UptimeSeconds float64           `json:"uptime_seconds"`
	MemTotalBytes uint64            `json:"mem_total_bytes"`
	MemAvailBytes uint64            `json:"mem_avail_bytes"`
	DiskTotalBytes uint64           `json:"disk_total_bytes"`
	DiskAvailBytes uint64           `json:"disk_avail_bytes"`
	TempCelsius   float64           `json:"temp_celsius"`
	Interfaces    []InterfaceStatus `json:"interfaces"`
}

// ReadSystemHealth collects router CPU load, memory, disk, temperature, uptime, and interface states.
func ReadSystemHealth(diskPath string) SystemHealth {
	var h SystemHealth

	// /proc/loadavg: "0.12 0.08 0.05 1/123 456"
	if data, err := os.ReadFile("/proc/loadavg"); err == nil {
		fields := strings.Fields(string(data))
		if len(fields) >= 3 {
			h.Load1, _ = strconv.ParseFloat(fields[0], 64)
			h.Load5, _ = strconv.ParseFloat(fields[1], 64)
			h.Load15, _ = strconv.ParseFloat(fields[2], 64)
		}
	}

	// /proc/uptime: "12345.67 98765.43"
	if data, err := os.ReadFile("/proc/uptime"); err == nil {
		fields := strings.Fields(string(data))
		if len(fields) >= 1 {
			h.UptimeSeconds, _ = strconv.ParseFloat(fields[0], 64)
		}
	}

	// /proc/meminfo
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			valKB, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				continue
			}
			switch fields[0] {
			case "MemTotal:":
				h.MemTotalBytes = valKB * 1024
			case "MemAvailable:":
				h.MemAvailBytes = valKB * 1024
			}
		}
	}

	// Disk usage for SQLite DB directory
	if diskPath == "" {
		diskPath = "/"
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(diskPath, &stat); err == nil && stat.Bsize > 0 {
		h.DiskTotalBytes = stat.Blocks * uint64(stat.Bsize)
		h.DiskAvailBytes = stat.Bavail * uint64(stat.Bsize)
	}

	// Thermal zones: pick max valid temperature
	if zones, err := filepath.Glob("/sys/class/thermal/thermal_zone*/temp"); err == nil {
		for _, z := range zones {
			if raw, err := os.ReadFile(z); err == nil {
				if milli, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64); err == nil && milli > 0 {
					c := milli / 1000.0
					if c < 150 && c > h.TempCelsius {
						h.TempCelsius = c
					}
				}
			}
		}
	}

	// Network interfaces from /sys/class/net
	if entries, err := os.ReadDir("/sys/class/net"); err == nil {
		for _, e := range entries {
			name := e.Name()
			if name == "lo" {
				continue
			}
			base := filepath.Join("/sys/class/net", name)
			state := readTrimmed(filepath.Join(base, "operstate"))
			mac := readTrimmed(filepath.Join(base, "address"))
			var speed int64
			if sp := readTrimmed(filepath.Join(base, "speed")); sp != "" {
				if n, err := strconv.ParseInt(sp, 10, 64); err == nil && n > 0 {
					speed = n
				}
			}
			h.Interfaces = append(h.Interfaces, InterfaceStatus{
				Name:      name,
				OperState: state,
				SpeedMbps: speed,
				MAC:       mac,
			})
		}
	}

	return h
}

func readTrimmed(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
