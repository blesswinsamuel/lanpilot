package store

import (
	"fmt"
	"time"
)

// ProbeSample records a single target reachability check.
type ProbeSample struct {
	Target    string
	ProbeType string
	Timestamp time.Time
	IsUp      bool
	LatencyMS float64
	JitterMS  float64
	LossRatio float64
}

// InternetStatusSample records the aggregated WAN health snapshot.
type InternetStatusSample struct {
	Timestamp  time.Time
	StatusCode float64 // 1.0 operational, 0.5 degraded, 0.0 down
	LatencyMS  float64
	JitterMS   float64
	LossRatio  float64
}

// OutageRecord records a WAN degradation or outage window.
type OutageRecord struct {
	ID              int64
	StartTime       time.Time
	EndTime         time.Time
	DurationSeconds float64
	Status          string
	Reason          string
}

// StatusSeriesPoint is a bucketed internet health point.
type StatusSeriesPoint struct {
	TimestampUnix int64
	Value         float64
	MinValue      float64
	MaxValue      float64
}

// RecordProbeBatch inserts target probe samples and the overall status sample in one transaction.
func (s *Store) RecordProbeBatch(overall InternetStatusSample, targets []ProbeSample) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	tx, err := s.writeDB.Begin()
	if err != nil {
		return fmt.Errorf("begin probe tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	ts := overall.Timestamp.Unix()
	if _, err := tx.Exec(
		`INSERT OR REPLACE INTO internet_status_samples(ts, status_code, latency_ms, jitter_ms, loss_ratio)
		 VALUES(?, ?, ?, ?, ?)`,
		ts, overall.StatusCode, overall.LatencyMS, overall.JitterMS, overall.LossRatio,
	); err != nil {
		return fmt.Errorf("insert internet_status_samples: %w", err)
	}

	if len(targets) > 0 {
		stmt, err := tx.Prepare(
			`INSERT OR REPLACE INTO probe_samples(target, probe_type, ts, is_up, latency_ms, jitter_ms, loss_ratio)
			 VALUES(?, ?, ?, ?, ?, ?, ?)`,
		)
		if err != nil {
			return fmt.Errorf("prepare probe_samples: %w", err)
		}
		defer stmt.Close()
		for _, t := range targets {
			up := 0
			if t.IsUp {
				up = 1
			}
			tUnix := t.Timestamp.Unix()
			if tUnix <= 0 {
				tUnix = ts
			}
			if _, err := stmt.Exec(t.Target, t.ProbeType, tUnix, up, t.LatencyMS, t.JitterMS, t.LossRatio); err != nil {
				return fmt.Errorf("exec probe_samples: %w", err)
			}
		}
	}

	return tx.Commit()
}

// QueryInternetStatusSeries returns bucketed overall WAN status/latency/jitter/loss series.
// field must be one of "status", "latency_seconds", "jitter_seconds", "loss_ratio".
func (s *Store) QueryInternetStatusSeries(field string, fromUnix, toUnix int64, stepSeconds int) ([]StatusSeriesPoint, error) {
	if stepSeconds <= 0 {
		stepSeconds = 60
	}
	var expr string
	switch field {
	case "status":
		expr = "status_code"
	case "latency_seconds":
		expr = "latency_ms / 1000.0"
	case "jitter_seconds":
		expr = "jitter_ms / 1000.0"
	case "loss_ratio":
		expr = "loss_ratio"
	default:
		return nil, fmt.Errorf("unknown internet series field %q", field)
	}

	q := fmt.Sprintf(`
		SELECT (ts / ?) * ? AS b, AVG(%s), MIN(%s), MAX(%s)
		FROM internet_status_samples
		WHERE ts >= ? AND ts <= ?
		GROUP BY b
		ORDER BY b ASC
	`, expr, expr, expr)
	rows, err := s.readDB.Query(q, stepSeconds, stepSeconds, fromUnix, toUnix)
	if err != nil {
		return nil, fmt.Errorf("query internet_status_samples: %w", err)
	}
	defer rows.Close()

	var out []StatusSeriesPoint
	for rows.Next() {
		var p StatusSeriesPoint
		if err := rows.Scan(&p.TimestampUnix, &p.Value, &p.MinValue, &p.MaxValue); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// TargetLatencySeries holds bucketed latency for a single probe target.
type TargetLatencySeries struct {
	Target    string
	ProbeType string
	Points    []StatusSeriesPoint
}

// QueryTargetProbeSeries returns bucketed series per target across [fromUnix, toUnix].
func (s *Store) QueryTargetProbeSeries(field, targetFilter string, fromUnix, toUnix int64, stepSeconds int) ([]TargetLatencySeries, error) {
	if stepSeconds <= 0 {
		stepSeconds = 60
	}
	var expr string
	switch field {
	case "latency_seconds":
		expr = "latency_ms / 1000.0"
	case "jitter_seconds":
		expr = "jitter_ms / 1000.0"
	case "loss_ratio":
		expr = "loss_ratio"
	default:
		return nil, fmt.Errorf("unknown target series field %q", field)
	}

	var rows interface {
		Next() bool
		Scan(dest ...any) error
		Close() error
		Err() error
	}
	var err error
	if targetFilter != "" {
		q := fmt.Sprintf(`
			SELECT target, probe_type, (ts / ?) * ? AS b, AVG(%s), MIN(%s), MAX(%s)
			FROM probe_samples
			WHERE target = ? AND ts >= ? AND ts <= ?
			GROUP BY target, probe_type, b
			ORDER BY target ASC, b ASC
		`, expr, expr, expr)
		rows, err = s.readDB.Query(q, stepSeconds, stepSeconds, targetFilter, fromUnix, toUnix)
	} else {
		q := fmt.Sprintf(`
			SELECT target, probe_type, (ts / ?) * ? AS b, AVG(%s), MIN(%s), MAX(%s)
			FROM probe_samples
			WHERE ts >= ? AND ts <= ?
			GROUP BY target, probe_type, b
			ORDER BY target ASC, b ASC
		`, expr, expr, expr)
		rows, err = s.readDB.Query(q, stepSeconds, stepSeconds, fromUnix, toUnix)
	}
	if err != nil {
		return nil, fmt.Errorf("query probe_samples: %w", err)
	}
	defer rows.Close()

	byTarget := make(map[string]int)
	var out []TargetLatencySeries
	for rows.Next() {
		var target, ptype string
		var p StatusSeriesPoint
		if err := rows.Scan(&target, &ptype, &p.TimestampUnix, &p.Value, &p.MinValue, &p.MaxValue); err != nil {
			return nil, err
		}
		idx, ok := byTarget[target]
		if !ok {
			idx = len(out)
			byTarget[target] = idx
			out = append(out, TargetLatencySeries{Target: target, ProbeType: ptype})
		}
		out[idx].Points = append(out[idx].Points, p)
	}
	return out, rows.Err()
}

// RecordOutageStart opens a new outage/degradation record.
func (s *Store) RecordOutageStart(status, reason string, startTime time.Time) (int64, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	res, err := s.writeDB.Exec(
		"INSERT INTO internet_outages(start_time, status, reason) VALUES(?, ?, ?)",
		startTime.Unix(), status, reason,
	)
	if err != nil {
		return 0, fmt.Errorf("insert outage start: %w", err)
	}
	return res.LastInsertId()
}

// RecordOutageEnd closes an active outage record.
func (s *Store) RecordOutageEnd(id int64, endTime time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	endUnix := endTime.Unix()
	res, err := s.writeDB.Exec(
		"UPDATE internet_outages SET end_time = ?, duration_seconds = MAX(0, ? - start_time) WHERE id = ?",
		endUnix, endUnix, id,
	)
	if err != nil {
		return fmt.Errorf("update outage end: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("outage %d not found", id)
	}
	return nil
}

// GetRecentOutages returns the most recent outage records.
func (s *Store) GetRecentOutages(limit int) ([]OutageRecord, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.readDB.Query(
		"SELECT id, start_time, end_time, duration_seconds, status, reason FROM internet_outages ORDER BY start_time DESC LIMIT ?",
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query recent outages: %w", err)
	}
	defer rows.Close()

	var out []OutageRecord
	for rows.Next() {
		var o OutageRecord
		var startUnix, endUnix int64
		if err := rows.Scan(&o.ID, &startUnix, &endUnix, &o.DurationSeconds, &o.Status, &o.Reason); err != nil {
			return nil, err
		}
		o.StartTime = time.Unix(startUnix, 0)
		if endUnix > 0 {
			o.EndTime = time.Unix(endUnix, 0)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
