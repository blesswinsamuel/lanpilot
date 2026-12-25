package tsdb

import (
	"fmt"
	"time"
)

type OutageRecord struct {
	ID              int64     `json:"id"`
	StartTime       time.Time `json:"start_time"`
	EndTime         time.Time `json:"end_time"`
	DurationSeconds float64   `json:"duration_seconds"`
	Status          string    `json:"status"`
	Reason          string    `json:"reason"`
}

func (d *DB) RecordOutageStart(status, reason string, startTime time.Time) (int64, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	res, err := d.writeDB.Exec(
		"INSERT INTO internet_outages(start_time, status, reason) VALUES(?, ?, ?)",
		startTime.Unix(), status, reason,
	)
	if err != nil {
		return 0, fmt.Errorf("insert outage start: %w", err)
	}
	return res.LastInsertId()
}

func (d *DB) RecordOutageEnd(id int64, endTime time.Time) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	endUnix := endTime.Unix()
	res, err := d.writeDB.Exec(
		"UPDATE internet_outages SET end_time = ?, duration_seconds = MAX(0, ? - start_time) WHERE id = ?",
		endUnix, endUnix, id,
	)
	if err != nil {
		return fmt.Errorf("update outage end: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("outage %d not found", id)
	}
	return nil
}

func (d *DB) GetRecentOutages(limit int) ([]OutageRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := d.readDB.Query(
		"SELECT id, start_time, end_time, duration_seconds, status, reason FROM internet_outages ORDER BY start_time DESC LIMIT ?",
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query recent outages: %w", err)
	}
	defer rows.Close()

	var outages []OutageRecord
	for rows.Next() {
		var o OutageRecord
		var startUnix, endUnix int64
		if err := rows.Scan(&o.ID, &startUnix, &endUnix, &o.DurationSeconds, &o.Status, &o.Reason); err != nil {
			return nil, fmt.Errorf("scan outage: %w", err)
		}
		o.StartTime = time.Unix(startUnix, 0)
		if endUnix > 0 {
			o.EndTime = time.Unix(endUnix, 0)
		}
		outages = append(outages, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate outages: %w", err)
	}
	return outages, nil
}
