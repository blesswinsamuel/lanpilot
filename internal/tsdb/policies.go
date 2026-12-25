package tsdb

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// DeviceOverride represents a temporary or manual runtime tag override stored in SQLite.
type DeviceOverride struct {
	ID        int64     `json:"id"`
	MAC       string    `json:"mac"`
	IP        string    `json:"ip"`
	Tag       string    `json:"tag"`
	Action    string    `json:"action"` // "add" or "remove"
	Reason    string    `json:"reason"`
	ExpiresAt time.Time `json:"expires_at"` // zero means indefinite
	CreatedAt time.Time `json:"created_at"`
}

// TagSchedule represents a recurring time-window tag override.
type TagSchedule struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	TargetType  string    `json:"target_type"`  // "device" or "tag"
	TargetValue string    `json:"target_value"` // MAC/IP/ID for device, or tag name for tag
	Tag         string    `json:"tag"`
	Action      string    `json:"action"`       // "add" or "remove"
	DaysOfWeek  []int     `json:"days_of_week"` // 0=Sun..6=Sat
	StartTime   string    `json:"start_time"`   // "HH:MM"
	EndTime     string    `json:"end_time"`     // "HH:MM"
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"created_at"`
}

// AuditEntry records a control-plane action for accountability.
type AuditEntry struct {
	ID        int64     `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	Actor     string    `json:"actor"`
	Action    string    `json:"action"`
	Target    string    `json:"target"`
	Details   string    `json:"details"`
}

// IsActiveAt reports whether the schedule window is active at the given local timestamp.
func (s TagSchedule) IsActiveAt(t time.Time) bool {
	if !s.Enabled {
		return false
	}
	startMin, err := parseHHMM(s.StartTime)
	if err != nil {
		return false
	}
	endMin, err := parseHHMM(s.EndTime)
	if err != nil {
		return false
	}
	curMin := t.Hour()*60 + t.Minute()
	curDay := int(t.Weekday())
	prevDay := (curDay + 6) % 7

	hasDay := func(d int) bool {
		if len(s.DaysOfWeek) == 0 {
			return true
		}
		for _, day := range s.DaysOfWeek {
			if day == d {
				return true
			}
		}
		return false
	}

	if startMin == endMin {
		// Whole day window for selected days
		return hasDay(curDay)
	}
	if startMin < endMin {
		return hasDay(curDay) && curMin >= startMin && curMin < endMin
	}
	// Overnight window (e.g. 21:00 -> 07:00)
	if curMin >= startMin && hasDay(curDay) {
		return true
	}
	if curMin < endMin && hasDay(prevDay) {
		return true
	}
	return false
}

func parseHHMM(raw string) (int, error) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 2 {
		return 0, fmt.Errorf("invalid time %q", raw)
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil || h < 0 || h > 23 {
		return 0, fmt.Errorf("invalid hour in %q", raw)
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil || m < 0 || m > 59 {
		return 0, fmt.Errorf("invalid minute in %q", raw)
	}
	return h*60 + m, nil
}

func formatDays(days []int) string {
	if len(days) == 0 {
		return "0,1,2,3,4,5,6"
	}
	parts := make([]string, 0, len(days))
	for _, d := range days {
		if d >= 0 && d <= 6 {
			parts = append(parts, strconv.Itoa(d))
		}
	}
	if len(parts) == 0 {
		return "0,1,2,3,4,5,6"
	}
	return strings.Join(parts, ",")
}

func parseDays(raw string) []int {
	if strings.TrimSpace(raw) == "" {
		return []int{0, 1, 2, 3, 4, 5, 6}
	}
	parts := strings.Split(raw, ",")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		d, err := strconv.Atoi(strings.TrimSpace(p))
		if err == nil && d >= 0 && d <= 6 {
			out = append(out, d)
		}
	}
	return out
}

// Device overrides CRUD

func (d *DB) CreateOverride(ov DeviceOverride) (DeviceOverride, error) {
	ov.MAC = strings.ToLower(strings.TrimSpace(ov.MAC))
	ov.IP = strings.TrimSpace(ov.IP)
	ov.Tag = strings.ToLower(strings.TrimSpace(ov.Tag))
	ov.Action = strings.ToLower(strings.TrimSpace(ov.Action))
	if ov.Action != "add" && ov.Action != "remove" {
		return DeviceOverride{}, fmt.Errorf("invalid override action %q (must be add or remove)", ov.Action)
	}
	if ov.Tag == "" {
		return DeviceOverride{}, fmt.Errorf("override tag is required")
	}
	if ov.MAC == "" && ov.IP == "" {
		return DeviceOverride{}, fmt.Errorf("override requires mac or ip")
	}
	if ov.CreatedAt.IsZero() {
		ov.CreatedAt = time.Now()
	}
	var expUnix int64
	if !ov.ExpiresAt.IsZero() {
		expUnix = ov.ExpiresAt.Unix()
	}

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	res, err := d.db.Exec(
		`INSERT INTO device_overrides(mac, ip, tag, action, reason, expires_at, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?)`,
		ov.MAC, ov.IP, ov.Tag, ov.Action, ov.Reason, expUnix, ov.CreatedAt.Unix(),
	)
	if err != nil {
		return DeviceOverride{}, fmt.Errorf("insert device override: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return DeviceOverride{}, err
	}
	ov.ID = id
	return ov, nil
}

func (d *DB) DeleteOverride(id int64) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	res, err := d.db.Exec("DELETE FROM device_overrides WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete device override: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("override %d not found", id)
	}
	return nil
}

func (d *DB) DeleteOverridesForDevice(mac, ip, tag string) error {
	mac = strings.ToLower(strings.TrimSpace(mac))
	ip = strings.TrimSpace(ip)
	tag = strings.ToLower(strings.TrimSpace(tag))

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	if mac != "" {
		_, err := d.db.Exec("DELETE FROM device_overrides WHERE mac = ? AND tag = ?", mac, tag)
		return err
	}
	_, err := d.db.Exec("DELETE FROM device_overrides WHERE ip = ? AND tag = ?", ip, tag)
	return err
}

func (d *DB) PurgeExpiredOverrides(now time.Time) (int64, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	res, err := d.db.Exec("DELETE FROM device_overrides WHERE expires_at > 0 AND expires_at <= ?", now.Unix())
	if err != nil {
		return 0, fmt.Errorf("purge expired overrides: %w", err)
	}
	return res.RowsAffected()
}

func (d *DB) ListActiveOverrides(now time.Time) ([]DeviceOverride, error) {
	rows, err := d.db.Query(
		`SELECT id, mac, ip, tag, action, reason, expires_at, created_at
		 FROM device_overrides
		 WHERE expires_at = 0 OR expires_at > ?
		 ORDER BY created_at DESC`,
		now.Unix(),
	)
	if err != nil {
		return nil, fmt.Errorf("list active overrides: %w", err)
	}
	defer rows.Close()

	var out []DeviceOverride
	for rows.Next() {
		var ov DeviceOverride
		var expUnix, createdUnix int64
		if err := rows.Scan(&ov.ID, &ov.MAC, &ov.IP, &ov.Tag, &ov.Action, &ov.Reason, &expUnix, &createdUnix); err != nil {
			continue
		}
		if expUnix > 0 {
			ov.ExpiresAt = time.Unix(expUnix, 0)
		}
		ov.CreatedAt = time.Unix(createdUnix, 0)
		out = append(out, ov)
	}
	return out, nil
}

// Tag schedules CRUD

func (d *DB) UpsertSchedule(s TagSchedule) (TagSchedule, error) {
	s.Name = strings.TrimSpace(s.Name)
	s.TargetType = strings.ToLower(strings.TrimSpace(s.TargetType))
	s.TargetValue = strings.TrimSpace(s.TargetValue)
	s.Tag = strings.ToLower(strings.TrimSpace(s.Tag))
	s.Action = strings.ToLower(strings.TrimSpace(s.Action))
	if s.Name == "" {
		return TagSchedule{}, fmt.Errorf("schedule name is required")
	}
	if s.TargetType != "device" && s.TargetType != "tag" {
		return TagSchedule{}, fmt.Errorf("invalid target_type %q", s.TargetType)
	}
	if s.TargetValue == "" {
		return TagSchedule{}, fmt.Errorf("target_value is required")
	}
	if s.Tag == "" {
		return TagSchedule{}, fmt.Errorf("tag is required")
	}
	if s.Action != "add" && s.Action != "remove" {
		return TagSchedule{}, fmt.Errorf("invalid action %q", s.Action)
	}
	if _, err := parseHHMM(s.StartTime); err != nil {
		return TagSchedule{}, err
	}
	if _, err := parseHHMM(s.EndTime); err != nil {
		return TagSchedule{}, err
	}
	if s.TargetType == "device" {
		s.TargetValue = strings.ToLower(s.TargetValue)
	}
	enabledInt := 0
	if s.Enabled {
		enabledInt = 1
	}
	daysStr := formatDays(s.DaysOfWeek)

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	if s.ID > 0 {
		res, err := d.db.Exec(
			`UPDATE tag_schedules
			 SET name = ?, target_type = ?, target_value = ?, tag = ?, action = ?, days_of_week = ?, start_time = ?, end_time = ?, enabled = ?
			 WHERE id = ?`,
			s.Name, s.TargetType, s.TargetValue, s.Tag, s.Action, daysStr, s.StartTime, s.EndTime, enabledInt, s.ID,
		)
		if err != nil {
			return TagSchedule{}, fmt.Errorf("update schedule: %w", err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			s.DaysOfWeek = parseDays(daysStr)
			return s, nil
		}
	}

	if s.CreatedAt.IsZero() {
		s.CreatedAt = time.Now()
	}
	res, err := d.db.Exec(
		`INSERT INTO tag_schedules(name, target_type, target_value, tag, action, days_of_week, start_time, end_time, enabled, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.Name, s.TargetType, s.TargetValue, s.Tag, s.Action, daysStr, s.StartTime, s.EndTime, enabledInt, s.CreatedAt.Unix(),
	)
	if err != nil {
		return TagSchedule{}, fmt.Errorf("insert schedule: %w", err)
	}
	s.ID, _ = res.LastInsertId()
	s.DaysOfWeek = parseDays(daysStr)
	return s, nil
}

func (d *DB) DeleteSchedule(id int64) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	res, err := d.db.Exec("DELETE FROM tag_schedules WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete schedule: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("schedule %d not found", id)
	}
	return nil
}

func (d *DB) ListSchedules() ([]TagSchedule, error) {
	rows, err := d.db.Query(
		`SELECT id, name, target_type, target_value, tag, action, days_of_week, start_time, end_time, enabled, created_at
		 FROM tag_schedules
		 ORDER BY name ASC, id ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list schedules: %w", err)
	}
	defer rows.Close()

	var out []TagSchedule
	for rows.Next() {
		var s TagSchedule
		var daysStr string
		var enabledInt int
		var createdUnix int64
		if err := rows.Scan(&s.ID, &s.Name, &s.TargetType, &s.TargetValue, &s.Tag, &s.Action, &daysStr, &s.StartTime, &s.EndTime, &enabledInt, &createdUnix); err != nil {
			continue
		}
		s.DaysOfWeek = parseDays(daysStr)
		s.Enabled = enabledInt != 0
		s.CreatedAt = time.Unix(createdUnix, 0)
		out = append(out, s)
	}
	return out, nil
}

// Audit log

func (d *DB) RecordAudit(actor, action, target, details string) error {
	if actor == "" {
		actor = "admin"
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	_, err := d.db.Exec(
		`INSERT INTO audit_log(timestamp_unix, actor, action, target, details) VALUES(?, ?, ?, ?, ?)`,
		time.Now().Unix(), actor, action, target, details,
	)
	if err != nil {
		return fmt.Errorf("insert audit log: %w", err)
	}
	return nil
}

func (d *DB) ListAuditLog(limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.db.Query(
		`SELECT id, timestamp_unix, actor, action, target, details
		 FROM audit_log
		 ORDER BY timestamp_unix DESC, id DESC
		 LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list audit log: %w", err)
	}
	defer rows.Close()

	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var tsUnix int64
		if err := rows.Scan(&e.ID, &tsUnix, &e.Actor, &e.Action, &e.Target, &e.Details); err != nil {
			continue
		}
		e.Timestamp = time.Unix(tsUnix, 0)
		out = append(out, e)
	}
	return out, nil
}
