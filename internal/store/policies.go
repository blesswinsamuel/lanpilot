package store

import (
	"fmt"
	"net"
	"slices"
	"sort"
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

// AuditEntry records a control-plane action.
type AuditEntry struct {
	ID        int64
	Timestamp time.Time
	Actor     string
	Action    string
	Target    string
	Details   string
}

// IsActiveAt reports whether the schedule window is active at local timestamp t.
func (sc TagSchedule) IsActiveAt(t time.Time) bool {
	if !sc.Enabled {
		return false
	}
	startMin, err := parseHHMM(sc.StartTime)
	if err != nil {
		return false
	}
	endMin, err := parseHHMM(sc.EndTime)
	if err != nil {
		return false
	}
	curMin := t.Hour()*60 + t.Minute()
	curDay := int(t.Weekday())
	prevDay := (curDay + 6) % 7

	hasDay := func(d int) bool {
		if len(sc.DaysOfWeek) == 0 {
			return true
		}
		return slices.Contains(sc.DaysOfWeek, d)
	}

	if startMin == endMin {
		return hasDay(curDay)
	}
	if startMin < endMin {
		return hasDay(curDay) && curMin >= startMin && curMin < endMin
	}
	return (curMin >= startMin && hasDay(curDay)) || (curMin < endMin && hasDay(prevDay))
}

// NextTransition returns the next local time after t when this schedule turns on or off.
// Returns zero time if disabled or always active (full-day every day).
func (sc TagSchedule) NextTransition(t time.Time) time.Time {
	if !sc.Enabled {
		return time.Time{}
	}
	startMin, err := parseHHMM(sc.StartTime)
	if err != nil {
		return time.Time{}
	}
	endMin, err := parseHHMM(sc.EndTime)
	if err != nil {
		return time.Time{}
	}
	// Check up to 8 days ahead for the earliest start or end boundary.
	base := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	var earliest time.Time
	for dayOffset := 0; dayOffset <= 8; dayOffset++ {
		day := base.AddDate(0, 0, dayOffset)
		for _, mins := range []int{startMin, endMin} {
			cand := day.Add(time.Duration(mins) * time.Minute)
			if cand.After(t) {
				if earliest.IsZero() || cand.Before(earliest) {
					earliest = cand
				}
			}
		}
		if !earliest.IsZero() {
			return earliest
		}
	}
	return earliest
}

func normalizeHHMM(raw string) (string, int, error) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 2 {
		return "", 0, fmt.Errorf("invalid time %q", raw)
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil || h < 0 || h > 23 {
		return "", 0, fmt.Errorf("invalid hour in %q", raw)
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil || m < 0 || m > 59 {
		return "", 0, fmt.Errorf("invalid minute in %q", raw)
	}
	return fmt.Sprintf("%02d:%02d", h, m), h*60 + m, nil
}

func parseHHMM(raw string) (int, error) {
	_, mins, err := normalizeHHMM(raw)
	return mins, err
}

func formatDays(days []int) (string, error) {
	if len(days) == 0 {
		return "0,1,2,3,4,5,6", nil
	}
	seen := make(map[int]bool, len(days))
	out := make([]int, 0, len(days))
	for _, d := range days {
		if d < 0 || d > 6 {
			return "", fmt.Errorf("invalid day of week %d (must be 0..6)", d)
		}
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	sort.Ints(out)
	parts := make([]string, len(out))
	for i, d := range out {
		parts[i] = strconv.Itoa(d)
	}
	return strings.Join(parts, ","), nil
}

func parseDays(raw string) ([]int, error) {
	if strings.TrimSpace(raw) == "" {
		return []int{0, 1, 2, 3, 4, 5, 6}, nil
	}
	parts := strings.Split(raw, ",")
	seen := make(map[int]bool, len(parts))
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		d, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || d < 0 || d > 6 {
			return nil, fmt.Errorf("invalid stored day of week %q", p)
		}
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	sort.Ints(out)
	return out, nil
}

func (s *Store) loadOverridesLocked() error {
	rows, err := s.readDB.Query(
		`SELECT id, mac, ip, tag, action, reason, expires_at, created_at
		 FROM device_overrides ORDER BY created_at DESC`,
	)
	if err != nil {
		return fmt.Errorf("list overrides: %w", err)
	}
	defer rows.Close()

	var out []DeviceOverride
	var minExp int64
	for rows.Next() {
		var ov DeviceOverride
		var expUnix, createdUnix int64
		if err := rows.Scan(&ov.ID, &ov.MAC, &ov.IP, &ov.Tag, &ov.Action, &ov.Reason, &expUnix, &createdUnix); err != nil {
			return err
		}
		if expUnix > 0 {
			ov.ExpiresAt = time.Unix(expUnix, 0)
			if minExp == 0 || expUnix < minExp {
				minExp = expUnix
			}
		}
		ov.CreatedAt = time.Unix(createdUnix, 0)
		out = append(out, ov)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.overridesCache = out
	s.nextOverrideExpiry = minExp
	s.overridesLoaded = true
	return nil
}

func (s *Store) invalidateOverridesCache() {
	s.policyCacheMu.Lock()
	s.overridesLoaded = false
	s.policyCacheMu.Unlock()
}

func (s *Store) invalidateSchedulesCache() {
	s.policyCacheMu.Lock()
	s.schedulesLoaded = false
	s.policyCacheMu.Unlock()
}

// CreateOverride inserts a new device tag override.
func (s *Store) CreateOverride(ov DeviceOverride) (DeviceOverride, error) {
	ov.MAC = strings.ToLower(strings.TrimSpace(ov.MAC))
	ov.IP = strings.TrimSpace(ov.IP)
	ov.Tag = strings.ToLower(strings.TrimSpace(ov.Tag))
	ov.Action = strings.ToLower(strings.TrimSpace(ov.Action))
	if ov.Action != "add" && ov.Action != "remove" {
		return DeviceOverride{}, fmt.Errorf("invalid override action %q (must be add or remove)", ov.Action)
	}
	if ov.Tag == "" || strings.ContainsAny(ov.Tag, " \t\r\n,;/#{}") {
		return DeviceOverride{}, fmt.Errorf("invalid override tag %q", ov.Tag)
	}
	if ov.MAC == "" && ov.IP == "" {
		return DeviceOverride{}, fmt.Errorf("override requires mac or ip")
	}
	if ov.MAC != "" {
		hw, err := net.ParseMAC(ov.MAC)
		if err != nil {
			return DeviceOverride{}, fmt.Errorf("invalid override MAC %q: %w", ov.MAC, err)
		}
		ov.MAC = strings.ToLower(hw.String())
	}
	if ov.IP != "" {
		ip := net.ParseIP(ov.IP)
		if ip == nil {
			return DeviceOverride{}, fmt.Errorf("invalid override IP %q", ov.IP)
		}
		ov.IP = ip.String()
	}
	if ov.CreatedAt.IsZero() {
		ov.CreatedAt = time.Now()
	}
	var expUnix int64
	if !ov.ExpiresAt.IsZero() {
		expUnix = ov.ExpiresAt.Unix()
	}

	s.writeMu.Lock()
	res, err := s.writeDB.Exec(
		`INSERT INTO device_overrides(mac, ip, tag, action, reason, expires_at, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?)`,
		ov.MAC, ov.IP, ov.Tag, ov.Action, ov.Reason, expUnix, ov.CreatedAt.Unix(),
	)
	var id int64
	if err == nil {
		id, err = res.LastInsertId()
	}
	s.writeMu.Unlock()
	if err != nil {
		return DeviceOverride{}, fmt.Errorf("insert device override: %w", err)
	}
	s.invalidateOverridesCache()
	ov.ID = id
	return ov, nil
}

// DeleteOverride removes a device override by ID.
func (s *Store) DeleteOverride(id int64) error {
	s.writeMu.Lock()
	res, err := s.writeDB.Exec("DELETE FROM device_overrides WHERE id = ?", id)
	var n int64
	if err == nil {
		n, err = res.RowsAffected()
	}
	s.writeMu.Unlock()
	if err != nil {
		return fmt.Errorf("delete device override: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("override %d not found", id)
	}
	s.invalidateOverridesCache()
	return nil
}

// PurgeExpiredOverrides removes overrides whose expiry <= now.
func (s *Store) PurgeExpiredOverrides(now time.Time) (int64, error) {
	s.writeMu.Lock()
	res, err := s.writeDB.Exec("DELETE FROM device_overrides WHERE expires_at > 0 AND expires_at <= ?", now.Unix())
	var n int64
	if err == nil {
		n, err = res.RowsAffected()
	}
	s.writeMu.Unlock()
	if err != nil {
		return 0, fmt.Errorf("purge expired overrides: %w", err)
	}
	if n > 0 {
		s.invalidateOverridesCache()
	}
	return n, nil
}

// ListActiveOverrides returns overrides that have not yet expired at now.
func (s *Store) ListActiveOverrides(now time.Time) ([]DeviceOverride, error) {
	s.policyCacheMu.Lock()
	if !s.overridesLoaded {
		if err := s.loadOverridesLocked(); err != nil {
			s.policyCacheMu.Unlock()
			return nil, err
		}
	}
	nowUnix := now.Unix()
	var out []DeviceOverride
	for _, ov := range s.overridesCache {
		if ov.ExpiresAt.IsZero() || ov.ExpiresAt.Unix() > nowUnix {
			out = append(out, ov)
		}
	}
	s.policyCacheMu.Unlock()
	return out, nil
}

// NextOverrideExpiry returns the earliest future expiration time among active overrides.
func (s *Store) NextOverrideExpiry(now time.Time) time.Time {
	s.policyCacheMu.Lock()
	defer s.policyCacheMu.Unlock()
	if !s.overridesLoaded {
		if err := s.loadOverridesLocked(); err != nil {
			return time.Time{}
		}
	}
	nowUnix := now.Unix()
	var earliest int64
	for _, ov := range s.overridesCache {
		exp := ov.ExpiresAt.Unix()
		if !ov.ExpiresAt.IsZero() && exp > nowUnix && (earliest == 0 || exp < earliest) {
			earliest = exp
		}
	}
	if earliest == 0 {
		return time.Time{}
	}
	return time.Unix(earliest, 0)
}

// HasExpiredOverrides reports whether any override has expired by now.
func (s *Store) HasExpiredOverrides(now time.Time) bool {
	s.policyCacheMu.Lock()
	defer s.policyCacheMu.Unlock()
	if !s.overridesLoaded {
		if err := s.loadOverridesLocked(); err != nil {
			return true
		}
	}
	return s.nextOverrideExpiry > 0 && now.Unix() >= s.nextOverrideExpiry
}

// UpsertSchedule inserts or updates a recurring tag schedule (preserving CreatedAt on update).
func (s *Store) UpsertSchedule(sc TagSchedule) (TagSchedule, error) {
	sc.Name = strings.TrimSpace(sc.Name)
	sc.TargetType = strings.ToLower(strings.TrimSpace(sc.TargetType))
	sc.TargetValue = strings.TrimSpace(sc.TargetValue)
	sc.Tag = strings.ToLower(strings.TrimSpace(sc.Tag))
	sc.Action = strings.ToLower(strings.TrimSpace(sc.Action))
	if sc.Name == "" {
		return TagSchedule{}, fmt.Errorf("schedule name is required")
	}
	if sc.TargetType != "device" && sc.TargetType != "tag" {
		return TagSchedule{}, fmt.Errorf("invalid target_type %q", sc.TargetType)
	}
	if sc.TargetValue == "" {
		return TagSchedule{}, fmt.Errorf("target_value is required")
	}
	if sc.Tag == "" || strings.ContainsAny(sc.Tag, " \t\r\n,;/#{}") {
		return TagSchedule{}, fmt.Errorf("invalid schedule tag %q", sc.Tag)
	}
	if sc.Action != "add" && sc.Action != "remove" {
		return TagSchedule{}, fmt.Errorf("invalid action %q", sc.Action)
	}
	startNorm, _, err := normalizeHHMM(sc.StartTime)
	if err != nil {
		return TagSchedule{}, err
	}
	endNorm, _, err := normalizeHHMM(sc.EndTime)
	if err != nil {
		return TagSchedule{}, err
	}
	sc.StartTime = startNorm
	sc.EndTime = endNorm
	if sc.TargetType == "device" {
		sc.TargetValue = strings.ToLower(sc.TargetValue)
	}
	enabledInt := 0
	if sc.Enabled {
		enabledInt = 1
	}
	daysStr, err := formatDays(sc.DaysOfWeek)
	if err != nil {
		return TagSchedule{}, err
	}
	parsedDays, err := parseDays(daysStr)
	if err != nil {
		return TagSchedule{}, err
	}

	s.writeMu.Lock()
	if sc.ID > 0 {
		var createdUnix int64
		err := s.writeDB.QueryRow(
			`UPDATE tag_schedules
			 SET name = ?, target_type = ?, target_value = ?, tag = ?, action = ?, days_of_week = ?, start_time = ?, end_time = ?, enabled = ?
			 WHERE id = ?
			 RETURNING created_at`,
			sc.Name, sc.TargetType, sc.TargetValue, sc.Tag, sc.Action, daysStr, sc.StartTime, sc.EndTime, enabledInt, sc.ID,
		).Scan(&createdUnix)
		s.writeMu.Unlock()
		if err != nil {
			if strings.Contains(err.Error(), "no rows") {
				return TagSchedule{}, fmt.Errorf("schedule %d not found", sc.ID)
			}
			return TagSchedule{}, fmt.Errorf("update schedule: %w", err)
		}
		s.invalidateSchedulesCache()
		sc.DaysOfWeek = parsedDays
		sc.CreatedAt = time.Unix(createdUnix, 0)
		return sc, nil
	}

	if sc.CreatedAt.IsZero() {
		sc.CreatedAt = time.Now()
	}
	res, err := s.writeDB.Exec(
		`INSERT INTO tag_schedules(name, target_type, target_value, tag, action, days_of_week, start_time, end_time, enabled, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sc.Name, sc.TargetType, sc.TargetValue, sc.Tag, sc.Action, daysStr, sc.StartTime, sc.EndTime, enabledInt, sc.CreatedAt.Unix(),
	)
	if err == nil {
		sc.ID, err = res.LastInsertId()
	}
	s.writeMu.Unlock()
	if err != nil {
		return TagSchedule{}, fmt.Errorf("insert schedule: %w", err)
	}
	s.invalidateSchedulesCache()
	sc.DaysOfWeek = parsedDays
	return sc, nil
}

// DeleteSchedule removes a tag schedule by ID.
func (s *Store) DeleteSchedule(id int64) error {
	s.writeMu.Lock()
	res, err := s.writeDB.Exec("DELETE FROM tag_schedules WHERE id = ?", id)
	var n int64
	if err == nil {
		n, err = res.RowsAffected()
	}
	s.writeMu.Unlock()
	if err != nil {
		return fmt.Errorf("delete schedule: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("schedule %d not found", id)
	}
	s.invalidateSchedulesCache()
	return nil
}

func cloneSchedules(src []TagSchedule) []TagSchedule {
	if len(src) == 0 {
		return nil
	}
	out := make([]TagSchedule, len(src))
	for i, sc := range src {
		cp := sc
		if sc.DaysOfWeek != nil {
			cp.DaysOfWeek = slices.Clone(sc.DaysOfWeek)
		}
		out[i] = cp
	}
	return out
}

// ListSchedules returns all configured recurring tag schedules.
func (s *Store) ListSchedules() ([]TagSchedule, error) {
	s.policyCacheMu.RLock()
	if s.schedulesLoaded {
		out := cloneSchedules(s.schedulesCache)
		s.policyCacheMu.RUnlock()
		return out, nil
	}
	s.policyCacheMu.RUnlock()

	s.policyCacheMu.Lock()
	defer s.policyCacheMu.Unlock()
	if s.schedulesLoaded {
		return cloneSchedules(s.schedulesCache), nil
	}

	rows, err := s.readDB.Query(
		`SELECT id, name, target_type, target_value, tag, action, days_of_week, start_time, end_time, enabled, created_at
		 FROM tag_schedules ORDER BY name ASC, id ASC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list schedules: %w", err)
	}
	defer rows.Close()

	var out []TagSchedule
	for rows.Next() {
		var sc TagSchedule
		var daysStr string
		var enabledInt int
		var createdUnix int64
		if err := rows.Scan(&sc.ID, &sc.Name, &sc.TargetType, &sc.TargetValue, &sc.Tag, &sc.Action, &daysStr, &sc.StartTime, &sc.EndTime, &enabledInt, &createdUnix); err != nil {
			return nil, err
		}
		days, err := parseDays(daysStr)
		if err != nil {
			return nil, fmt.Errorf("schedule %d: %w", sc.ID, err)
		}
		sc.DaysOfWeek = days
		sc.Enabled = enabledInt != 0
		sc.CreatedAt = time.Unix(createdUnix, 0)
		out = append(out, sc)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.schedulesCache = out
	s.schedulesLoaded = true
	return cloneSchedules(s.schedulesCache), nil
}

// RecordAudit appends an entry to the control-plane audit log.
func (s *Store) RecordAudit(actor, action, target, details string) error {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = "admin"
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.writeDB.Exec(
		`INSERT INTO audit_log(timestamp_unix, actor, action, target, details) VALUES(?, ?, ?, ?, ?)`,
		time.Now().Unix(), actor, action, target, details,
	)
	return err
}

// ListAuditLog returns recent audit log entries.
func (s *Store) ListAuditLog(limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.readDB.Query(
		`SELECT id, timestamp_unix, actor, action, target, details
		 FROM audit_log ORDER BY timestamp_unix DESC, id DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var tsUnix int64
		if err := rows.Scan(&e.ID, &tsUnix, &e.Actor, &e.Action, &e.Target, &e.Details); err != nil {
			return nil, err
		}
		e.Timestamp = time.Unix(tsUnix, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}
