package tsdb

import (
	"context"
	"fmt"
	"log"
	"slices"
	"time"
)

const (
	defaultRawRetention  = 24 * time.Hour
	retentionSeriesBatch = 25
	auxTableRetention    = 90 * 24 * time.Hour
	staleDeviceRetain    = 180 * 24 * time.Hour
)

// PurgeOlderThan deletes expired raw samples (capped at defaultRawRetention) and expired
// rollup buckets per series via PRIMARY KEY range deletes in short batches, then prunes
// orphaned series and secondary append-only tables.
func (d *DB) PurgeOlderThan(retention time.Duration) (int64, error) {
	now := time.Now()
	rawRetention := min(retention, defaultRawRetention)
	rawCutoff := now.Add(-rawRetention).Unix()
	rollupCutoff := now.Add(-retention).Unix()

	d.cacheMu.RLock()
	seriesIDs := make([]int64, 0, len(d.seriesMeta))
	for id := range d.seriesMeta {
		seriesIDs = append(seriesIDs, id)
	}
	d.cacheMu.RUnlock()
	slices.Sort(seriesIDs)

	var totalDeleted int64
	for start := 0; start < len(seriesIDs); start += retentionSeriesBatch {
		end := min(start+retentionSeriesBatch, len(seriesIDs))
		deleted, err := d.purgeSeriesBatch(seriesIDs[start:end], rawCutoff, rollupCutoff)
		totalDeleted += deleted
		if err != nil {
			return totalDeleted, err
		}
	}

	// Prune orphaned series across raw and rollup tables and refresh caches.
	d.writeMu.Lock()
	sRes, sErr := d.writeDB.Exec(`
		DELETE FROM series
		WHERE NOT EXISTS (SELECT 1 FROM samples WHERE samples.series_id = series.id)
		  AND NOT EXISTS (SELECT 1 FROM samples_5m WHERE samples_5m.series_id = series.id)
		  AND NOT EXISTS (SELECT 1 FROM samples_1h WHERE samples_1h.series_id = series.id)
	`)
	d.writeMu.Unlock()
	if sErr != nil {
		return totalDeleted, sErr
	}
	if sn, _ := sRes.RowsAffected(); sn > 0 {
		if err := d.loadSeriesCache(); err != nil {
			log.Printf("warn: failed reloading series cache after prune: %v", err)
		} else {
			d.cacheMu.RLock()
			d.writeMu.Lock()
			for id := range d.lastSampleTS {
				if _, ok := d.seriesMeta[id]; !ok {
					delete(d.lastSampleTS, id)
				}
			}
			d.writeMu.Unlock()
			d.cacheMu.RUnlock()
		}
	}

	// Bound secondary append-only tables.
	auxThreshold := now.Add(-auxTableRetention).Unix()
	deviceThreshold := now.Add(-staleDeviceRetain).Unix()
	d.writeMu.Lock()
	_, _ = d.writeDB.Exec("DELETE FROM internet_outages WHERE start_time < ? AND end_time > 0", auxThreshold)
	_, _ = d.writeDB.Exec("DELETE FROM ddns_history WHERE timestamp_unix < ?", auxThreshold)
	_, _ = d.writeDB.Exec("DELETE FROM audit_log WHERE timestamp_unix < ?", auxThreshold)
	ovRes, ovErr := d.writeDB.Exec("DELETE FROM device_overrides WHERE expires_at > 0 AND expires_at <= ?", now.Unix())
	devRes, devErr := d.writeDB.Exec("DELETE FROM devices WHERE last_seen < ?", deviceThreshold)
	d.writeMu.Unlock()

	if ovErr == nil {
		if n, _ := ovRes.RowsAffected(); n > 0 {
			d.invalidateOverridesCache()
		}
	}
	if devErr == nil {
		if n, _ := devRes.RowsAffected(); n > 0 {
			d.devicesCacheMu.Lock()
			d.devicesLoaded = false
			d.devicesCacheMu.Unlock()
		}
	}

	if !d.isMemory {
		_, _ = d.writeDB.Exec("PRAGMA optimize")
		_, _ = d.writeDB.Exec("PRAGMA wal_checkpoint(PASSIVE)")
	}

	return totalDeleted, nil
}

func (d *DB) purgeSeriesBatch(ids []int64, rawCutoff, rollupCutoff int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.writeDB.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin purge tx: %w", err)
	}
	defer tx.Rollback()

	stmtRaw, err := tx.Prepare("DELETE FROM samples WHERE series_id = ? AND timestamp < ?")
	if err != nil {
		return 0, fmt.Errorf("prepare purge raw: %w", err)
	}
	defer stmtRaw.Close()

	stmt5m, err := tx.Prepare("DELETE FROM samples_5m WHERE series_id = ? AND bucket < ?")
	if err != nil {
		return 0, fmt.Errorf("prepare purge 5m: %w", err)
	}
	defer stmt5m.Close()

	stmt1h, err := tx.Prepare("DELETE FROM samples_1h WHERE series_id = ? AND bucket < ?")
	if err != nil {
		return 0, fmt.Errorf("prepare purge 1h: %w", err)
	}
	defer stmt1h.Close()

	var deleted int64
	for _, id := range ids {
		res, err := stmtRaw.Exec(id, rawCutoff)
		if err != nil {
			return deleted, fmt.Errorf("purge raw series %d: %w", id, err)
		}
		if n, err := res.RowsAffected(); err == nil {
			deleted += n
		}
		if _, err := stmt5m.Exec(id, rollupCutoff); err != nil {
			return deleted, fmt.Errorf("purge 5m series %d: %w", id, err)
		}
		if _, err := stmt1h.Exec(id, rollupCutoff); err != nil {
			return deleted, fmt.Errorf("purge 1h series %d: %w", id, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit purge tx: %w", err)
	}
	return deleted, nil
}

func (d *DB) StartRetentionWorker(ctx context.Context, interval time.Duration, retention time.Duration) {
	if interval <= 0 {
		interval = time.Hour
	}
	d.workerWG.Add(1)
	go func() {
		defer d.workerWG.Done()
		run := func() {
			deleted, err := d.PurgeOlderThan(retention)
			if err != nil {
				log.Printf("error purging old samples: %v", err)
			} else if deleted > 0 {
				log.Printf("purged %d expired metric samples", deleted)
			}
		}

		// Run an initial cleanup shortly after boot so restarts still enforce retention.
		initTimer := time.NewTimer(10 * time.Second)
		defer initTimer.Stop()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-initTimer.C:
				run()
			case <-ticker.C:
				run()
			case <-ctx.Done():
				return
			}
		}
	}()
}
