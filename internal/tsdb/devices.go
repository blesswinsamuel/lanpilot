package tsdb

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// UpsertDevices updates device state in batch within a single transaction.
func (d *DB) UpsertDevices(devices []PersistedDevice) error {
	if len(devices) == 0 {
		return nil
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.writeDB.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	q := `
	INSERT INTO devices (mac, ip, hostname, interface, first_seen, last_seen)
	VALUES (?, ?, ?, ?, ?, ?)
	ON CONFLICT(mac) DO UPDATE SET
		ip = CASE WHEN excluded.ip != '' AND excluded.last_seen >= devices.last_seen THEN excluded.ip ELSE devices.ip END,
		hostname = CASE WHEN excluded.hostname != '' THEN excluded.hostname ELSE devices.hostname END,
		interface = CASE WHEN excluded.interface != '' AND excluded.last_seen >= devices.last_seen THEN excluded.interface ELSE devices.interface END,
		first_seen = MIN(devices.first_seen, excluded.first_seen),
		last_seen = MAX(devices.last_seen, excluded.last_seen)
	`
	stmt, err := tx.Prepare(q)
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

	d.devicesCacheMu.Lock()
	d.devicesLoaded = false
	d.devicesCacheMu.Unlock()
	return nil
}

func (d *DB) UpsertDevice(hwAddr, ipAddr, hostname, iface string, seenAt time.Time) error {
	return d.UpsertDevices([]PersistedDevice{
		{
			HWAddr:    hwAddr,
			IPAddr:    ipAddr,
			Hostname:  hostname,
			Device:    iface,
			FirstSeen: seenAt,
			LastSeen:  seenAt,
		},
	})
}

func (d *DB) GetPersistedDevices() ([]PersistedDevice, error) {
	d.devicesCacheMu.RLock()
	if d.devicesLoaded {
		out := slices.Clone(d.devicesCache)
		d.devicesCacheMu.RUnlock()
		return out, nil
	}
	d.devicesCacheMu.RUnlock()

	d.devicesCacheMu.Lock()
	defer d.devicesCacheMu.Unlock()
	if d.devicesLoaded {
		return slices.Clone(d.devicesCache), nil
	}

	rows, err := d.readDB.Query("SELECT mac, ip, hostname, interface, first_seen, last_seen FROM devices ORDER BY last_seen DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var devices []PersistedDevice
	for rows.Next() {
		var dev PersistedDevice
		var firstUnix, lastUnix int64
		if err := rows.Scan(&dev.HWAddr, &dev.IPAddr, &dev.Hostname, &dev.Device, &firstUnix, &lastUnix); err != nil {
			return nil, fmt.Errorf("scan device: %w", err)
		}
		dev.FirstSeen = time.Unix(firstUnix, 0)
		dev.LastSeen = time.Unix(lastUnix, 0)
		devices = append(devices, dev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate devices: %w", err)
	}

	d.devicesCache = devices
	d.devicesLoaded = true
	return slices.Clone(d.devicesCache), nil
}
