package tsdb

import (
	"context"
	"log"
	"time"
)

const (
	retentionBatchSize  = 10000
	auxTableRetention   = 90 * 24 * time.Hour
	staleDeviceRetain   = 180 * 24 * time.Hour
)

// PurgeOlderThan deletes expired samples in bounded batches so writers are not starved,
// then prunes orphaned series rows and secondary append-only tables.
func (d *DB) PurgeOlderThan(retention time.Duration) (int64, error) {
	now := time.Now()
	sampleThreshold := now.Add(-retention).Unix()
	var totalDeleted int64

	for {
		d.writeMu.Lock()
		res, err := d.db.Exec(
			`DELETE FROM samples WHERE (series_id, timestamp) IN (
				SELECT series_id, timestamp FROM samples WHERE timestamp < ? LIMIT ?
			)`,
			sampleThreshold, retentionBatchSize,
		)
		d.writeMu.Unlock()
		if err != nil {
			return totalDeleted, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return totalDeleted, err
		}
		totalDeleted += n
		if n < retentionBatchSize {
			break
		}
	}

	// Prune orphaned series and refresh in-memory caches.
	d.writeMu.Lock()
	sRes, sErr := d.db.Exec(
		`DELETE FROM series WHERE NOT EXISTS (SELECT 1 FROM samples WHERE samples.series_id = series.id)`,
	)
	d.writeMu.Unlock()
	if sErr != nil {
		return totalDeleted, sErr
	}
	if sn, _ := sRes.RowsAffected(); sn > 0 {
		if err := d.loadSeriesCache(); err != nil {
			log.Printf("warn: failed reloading series cache after prune: %v", err)
		}
	}

	// Bound secondary append-only tables.
	auxThreshold := now.Add(-auxTableRetention).Unix()
	deviceThreshold := now.Add(-staleDeviceRetain).Unix()
	d.writeMu.Lock()
	_, _ = d.db.Exec("DELETE FROM internet_outages WHERE start_time < ? AND end_time > 0", auxThreshold)
	_, _ = d.db.Exec("DELETE FROM ddns_history WHERE timestamp_unix < ?", auxThreshold)
	_, _ = d.db.Exec("DELETE FROM audit_log WHERE timestamp_unix < ?", auxThreshold)
	_, _ = d.db.Exec("DELETE FROM device_overrides WHERE expires_at > 0 AND expires_at <= ?", now.Unix())
	_, _ = d.db.Exec("DELETE FROM devices WHERE last_seen < ?", deviceThreshold)
	d.writeMu.Unlock()

	if !d.isMemory {
		_, _ = d.db.Exec("PRAGMA optimize")
		_, _ = d.db.Exec("PRAGMA wal_checkpoint(PASSIVE)")
	}

	return totalDeleted, nil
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
