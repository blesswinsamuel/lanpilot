package store

import (
	"context"
	"log/slog"
	"time"
)

const (
	auxTableRetention = 90 * 24 * time.Hour
	staleDeviceRetain = 180 * 24 * time.Hour
)

// Purge deletes expired rows across all typed time-series and auxiliary tables.
func (s *Store) Purge(rawRetention, rollupRetention time.Duration) error {
	now := time.Now()
	if rawRetention <= 0 {
		rawRetention = 24 * time.Hour
	}
	if rollupRetention <= 0 {
		rollupRetention = 7 * 24 * time.Hour
	}
	rawCut := now.Add(-min(rawRetention, rollupRetention)).Unix()
	rollCut := now.Add(-rollupRetention).Unix()
	auxCut := now.Add(-auxTableRetention).Unix()
	devCut := now.Add(-staleDeviceRetain).Unix()
	nowUnix := now.Unix()

	s.writeMu.Lock()
	stmts := []struct {
		q   string
		arg int64
	}{
		{"DELETE FROM traffic_router_1m WHERE bucket < ?", rawCut},
		{"DELETE FROM traffic_device_1m WHERE bucket < ?", rawCut},
		{"DELETE FROM traffic_router_5m WHERE bucket < ?", rollCut},
		{"DELETE FROM traffic_device_5m WHERE bucket < ?", rollCut},
		{"DELETE FROM traffic_device_proto_5m WHERE bucket < ?", rollCut},
		{"DELETE FROM traffic_router_1h WHERE bucket < ?", auxCut},
		{"DELETE FROM traffic_device_1h WHERE bucket < ?", auxCut},
		{"DELETE FROM probe_samples WHERE ts < ?", rawCut},
		{"DELETE FROM internet_status_samples WHERE ts < ?", rollCut},
		{"DELETE FROM internet_outages WHERE start_time < ? AND end_time > 0", auxCut},
		{"DELETE FROM ddns_history WHERE timestamp_unix < ?", auxCut},
		{"DELETE FROM audit_log WHERE timestamp_unix < ?", auxCut},
		{"DELETE FROM events WHERE timestamp_unix < ?", auxCut},
		{"DELETE FROM revoked_sessions WHERE expires_at <= ?", nowUnix},
	}
	var firstErr error
	for _, st := range stmts {
		if _, err := s.writeDB.Exec(st.q, st.arg); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	ovRes, ovErr := s.writeDB.Exec("DELETE FROM device_overrides WHERE expires_at > 0 AND expires_at <= ?", nowUnix)
	devRes, devErr := s.writeDB.Exec("DELETE FROM devices WHERE last_seen < ?", devCut)
	s.writeMu.Unlock()

	if ovErr == nil {
		if n, _ := ovRes.RowsAffected(); n > 0 {
			s.invalidateOverridesCache()
		}
	}
	if devErr == nil {
		if n, _ := devRes.RowsAffected(); n > 0 {
			s.devicesCacheMu.Lock()
			s.devicesLoaded = false
			s.devicesCacheMu.Unlock()
		}
	}

	if !s.isMemory {
		_, _ = s.writeDB.Exec("PRAGMA optimize")
		_, _ = s.writeDB.Exec("PRAGMA wal_checkpoint(PASSIVE)")
	}
	return firstErr
}

// StartRetentionWorker periodically enforces retention until ctx is cancelled.
func (s *Store) StartRetentionWorker(ctx context.Context, interval, rawRetention, rollupRetention time.Duration) {
	if interval <= 0 {
		interval = time.Hour
	}
	s.workerWG.Add(1)
	go func() {
		defer s.workerWG.Done()
		initTimer := time.NewTimer(10 * time.Second)
		defer initTimer.Stop()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-initTimer.C:
				if err := s.Purge(rawRetention, rollupRetention); err != nil {
					slog.Error("retention purge failed", "err", err)
				}
			case <-ticker.C:
				if err := s.Purge(rawRetention, rollupRetention); err != nil {
					slog.Error("retention purge failed", "err", err)
				}
			case <-ctx.Done():
				return
			}
		}
	}()
}
