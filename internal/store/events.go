package store

import (
	"time"

	"github.com/blesswinsamuel/lanpilot/internal/events"
)

// RecordEvent persists an event from the events.Bus.
func (s *Store) RecordEvent(ev events.Event) (int64, error) {
	ts := ev.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	res, err := s.writeDB.Exec(
		`INSERT INTO events(timestamp_unix, kind, severity, title, message, target) VALUES(?, ?, ?, ?, ?, ?)`,
		ts.Unix(), string(ev.Kind), string(ev.Severity), ev.Title, ev.Message, ev.Target,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListEvents returns the most recent persisted events.
func (s *Store) ListEvents(limit int, kindFilter string) ([]events.Event, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var (
		rows interface {
			Next() bool
			Scan(dest ...any) error
			Close() error
			Err() error
		}
		err error
	)
	if kindFilter != "" {
		rows, err = s.readDB.Query(
			`SELECT id, timestamp_unix, kind, severity, title, message, target
			 FROM events WHERE kind = ? ORDER BY timestamp_unix DESC, id DESC LIMIT ?`,
			kindFilter, limit,
		)
	} else {
		rows, err = s.readDB.Query(
			`SELECT id, timestamp_unix, kind, severity, title, message, target
			 FROM events ORDER BY timestamp_unix DESC, id DESC LIMIT ?`,
			limit,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []events.Event
	for rows.Next() {
		var ev events.Event
		var tsUnix int64
		var kind, sev string
		if err := rows.Scan(&ev.ID, &tsUnix, &kind, &sev, &ev.Title, &ev.Message, &ev.Target); err != nil {
			return nil, err
		}
		ev.Timestamp = time.Unix(tsUnix, 0)
		ev.Kind = events.Kind(kind)
		ev.Severity = events.Severity(sev)
		out = append(out, ev)
	}
	return out, rows.Err()
}
