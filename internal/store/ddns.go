package store

import (
	"fmt"
	"time"
)

// DDNSEvent records a dynamic DNS update attempt.
type DDNSEvent struct {
	ID        int64
	Timestamp time.Time
	Provider  string
	IPv4      string
	IPv6      string
	Status    string
	Message   string
}

// RecordDDNSEvent stores a DDNS sync result.
func (s *Store) RecordDDNSEvent(timestamp time.Time, provider, ipv4, ipv6, status, message string) (int64, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	res, err := s.writeDB.Exec(
		"INSERT INTO ddns_history(timestamp_unix, provider, ipv4, ipv6, status, message) VALUES(?, ?, ?, ?, ?, ?)",
		timestamp.Unix(), provider, ipv4, ipv6, status, message,
	)
	if err != nil {
		return 0, fmt.Errorf("insert ddns event: %w", err)
	}
	return res.LastInsertId()
}

// GetRecentDDNSHistory returns the most recent DDNS update records.
func (s *Store) GetRecentDDNSHistory(limit int) ([]DDNSEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.readDB.Query(
		"SELECT id, timestamp_unix, provider, ipv4, ipv6, status, message FROM ddns_history ORDER BY timestamp_unix DESC LIMIT ?",
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query ddns history: %w", err)
	}
	defer rows.Close()

	var out []DDNSEvent
	for rows.Next() {
		var e DDNSEvent
		var tsUnix int64
		if err := rows.Scan(&e.ID, &tsUnix, &e.Provider, &e.IPv4, &e.IPv6, &e.Status, &e.Message); err != nil {
			return nil, err
		}
		e.Timestamp = time.Unix(tsUnix, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}
