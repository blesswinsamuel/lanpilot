package store

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// PersistedDevice tracks a historically seen LAN device keyed by normalized MAC.
type PersistedDevice struct {
	HWAddr    string
	IPAddr    string
	Hostname  string
	Device    string
	FirstSeen time.Time
	LastSeen  time.Time
}

// UpsertDevices updates device history in a single transaction.
func (s *Store) UpsertDevices(devices []PersistedDevice) error {
	if len(devices) == 0 {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	tx, err := s.writeDB.Begin()
	if err != nil {
		return fmt.Errorf("begin upsert devices tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(`
		INSERT INTO devices(mac, ip, hostname, interface, first_seen, last_seen)
		VALUES(?, ?, ?, ?, ?, ?)
		ON CONFLICT(mac) DO UPDATE SET
			ip = CASE WHEN excluded.ip != '' AND excluded.last_seen >= devices.last_seen THEN excluded.ip ELSE devices.ip END,
			hostname = CASE WHEN excluded.hostname != '' THEN excluded.hostname ELSE devices.hostname END,
			interface = CASE WHEN excluded.interface != '' AND excluded.last_seen >= devices.last_seen THEN excluded.interface ELSE devices.interface END,
			first_seen = MIN(devices.first_seen, excluded.first_seen),
			last_seen = MAX(devices.last_seen, excluded.last_seen)
	`)
	if err != nil {
		return fmt.Errorf("prepare upsert devices: %w", err)
	}
	defer stmt.Close()

	for _, dev := range devices {
		mac := strings.ToLower(strings.TrimSpace(dev.HWAddr))
		if mac == "" || mac == "00:00:00:00:00:00" {
			continue
		}
		firstUnix := dev.FirstSeen.Unix()
		lastUnix := dev.LastSeen.Unix()
		if firstUnix <= 0 {
			firstUnix = lastUnix
		}
		if _, err := stmt.Exec(mac, strings.TrimSpace(dev.IPAddr), strings.TrimSpace(dev.Hostname), strings.TrimSpace(dev.Device), firstUnix, lastUnix); err != nil {
			return fmt.Errorf("exec upsert device %s: %w", mac, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	s.devicesCacheMu.Lock()
	s.devicesLoaded = false
	s.devicesCacheMu.Unlock()
	return nil
}

// GetPersistedDevices returns all historically seen devices sorted by most recently seen.
func (s *Store) GetPersistedDevices() ([]PersistedDevice, error) {
	s.devicesCacheMu.RLock()
	if s.devicesLoaded {
		out := slices.Clone(s.devicesCache)
		s.devicesCacheMu.RUnlock()
		return out, nil
	}
	s.devicesCacheMu.RUnlock()

	s.devicesCacheMu.Lock()
	defer s.devicesCacheMu.Unlock()
	if s.devicesLoaded {
		return slices.Clone(s.devicesCache), nil
	}

	rows, err := s.readDB.Query("SELECT mac, ip, hostname, interface, first_seen, last_seen FROM devices ORDER BY last_seen DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []PersistedDevice
	for rows.Next() {
		var dev PersistedDevice
		var firstUnix, lastUnix int64
		if err := rows.Scan(&dev.HWAddr, &dev.IPAddr, &dev.Hostname, &dev.Device, &firstUnix, &lastUnix); err != nil {
			return nil, err
		}
		dev.FirstSeen = time.Unix(firstUnix, 0)
		dev.LastSeen = time.Unix(lastUnix, 0)
		out = append(out, dev)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	s.devicesCache = out
	s.devicesLoaded = true
	return slices.Clone(s.devicesCache), nil
}
