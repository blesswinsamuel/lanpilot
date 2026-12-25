package tsdb

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTSDB_InsertAndQuery(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	now := time.Now().Truncate(time.Second)
	samples := []Sample{
		{Metric: "traffic_bytes_rate", Labels: map[string]string{"direction": "ingress"}, Timestamp: now.Add(-20 * time.Second), Value: 1000},
		{Metric: "traffic_bytes_rate", Labels: map[string]string{"direction": "ingress"}, Timestamp: now.Add(-15 * time.Second), Value: 2000},
		{Metric: "traffic_bytes_rate", Labels: map[string]string{"direction": "ingress"}, Timestamp: now.Add(-10 * time.Second), Value: 3000},
		{Metric: "traffic_bytes_rate", Labels: map[string]string{"direction": "egress"}, Timestamp: now.Add(-10 * time.Second), Value: 500},
		{Metric: "internet_latency_seconds", Labels: map[string]string{"target": "1.1.1.1:53"}, Timestamp: now.Add(-10 * time.Second), Value: 0.012},
	}

	if err := db.InsertSamples(samples); err != nil {
		t.Fatalf("InsertSamples failed: %v", err)
	}

	// Query ingress traffic
	results, err := db.QueryRange("traffic_bytes_rate", map[string]string{"direction": "ingress"}, now.Add(-30*time.Second), now, 5)
	if err != nil {
		t.Fatalf("QueryRange failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 series, got %d", len(results))
	}
	if len(results[0].Points) == 0 {
		t.Fatalf("expected points, got 0")
	}

	// Query multiple metrics using QueryRanges
	multiResults, err := db.QueryRanges([]TimeSeriesQuerySpec{
		{MetricName: "traffic_bytes_rate", MatchLabels: map[string]string{"direction": "ingress"}},
		{MetricName: "traffic_bytes_rate", MatchLabels: map[string]string{"direction": "egress"}},
		{MetricName: "internet_latency_seconds"},
	}, now.Add(-30*time.Second), now, 5)
	if err != nil {
		t.Fatalf("QueryRanges failed: %v", err)
	}
	if len(multiResults) != 3 {
		t.Fatalf("expected 3 series from batch QueryRanges, got %d", len(multiResults))
	}

	// Verify purge
	deleted, err := db.PurgeOlderThan(1 * time.Second)
	if err != nil {
		t.Fatalf("PurgeOlderThan failed: %v", err)
	}
	if deleted != 5 {
		t.Fatalf("expected 5 deleted samples, got %d", deleted)
	}
}

func TestTSDB_DevicePersistence(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "devices.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	t1 := time.Now().Add(-10 * time.Minute).Truncate(time.Second)
	t2 := time.Now().Truncate(time.Second)

	// 1. Initial upsert
	if err := db.UpsertDevice("aa:bb:cc:dd:ee:01", "10.100.1.10", "my-laptop", "lan", t1); err != nil {
		t.Fatalf("UpsertDevice failed: %v", err)
	}

	devs, err := db.GetPersistedDevices()
	if err != nil {
		t.Fatalf("GetPersistedDevices failed: %v", err)
	}
	if len(devs) != 1 {
		t.Fatalf("expected 1 device, got %d", len(devs))
	}
	if devs[0].Hostname != "my-laptop" || devs[0].HWAddr != "aa:bb:cc:dd:ee:01" {
		t.Fatalf("unexpected device details: %+v", devs[0])
	}
	if !devs[0].FirstSeen.Equal(t1) || !devs[0].LastSeen.Equal(t1) {
		t.Fatalf("unexpected timestamps: first=%v, last=%v", devs[0].FirstSeen, devs[0].LastSeen)
	}

	// 2. Subsequent upsert with empty hostname should retain existing known hostname
	if err := db.UpsertDevice("aa:bb:cc:dd:ee:01", "10.100.1.10", "", "lan", t2); err != nil {
		t.Fatalf("UpsertDevice second call failed: %v", err)
	}

	devs, err = db.GetPersistedDevices()
	if err != nil {
		t.Fatalf("GetPersistedDevices failed: %v", err)
	}
	if len(devs) != 1 {
		t.Fatalf("expected 1 device, got %d", len(devs))
	}
	if devs[0].Hostname != "my-laptop" {
		t.Fatalf("expected hostname 'my-laptop' preserved, got %q", devs[0].Hostname)
	}
	if !devs[0].FirstSeen.Equal(t1) {
		t.Fatalf("first_seen should be preserved: got %v, want %v", devs[0].FirstSeen, t1)
	}
	if !devs[0].LastSeen.Equal(t2) {
		t.Fatalf("last_seen should be updated: got %v, want %v", devs[0].LastSeen, t2)
	}
}

func TestTSDB_OutagePersistence(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "outages.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	t1 := time.Now().Add(-5 * time.Minute).Truncate(time.Second)
	t2 := time.Now().Truncate(time.Second)

	id, err := db.RecordOutageStart("degraded", "High packet loss: 33%", t1)
	if err != nil {
		t.Fatalf("RecordOutageStart failed: %v", err)
	}
	if id <= 0 {
		t.Fatalf("expected positive id, got %d", id)
	}

	outages, err := db.GetRecentOutages(10)
	if err != nil {
		t.Fatalf("GetRecentOutages failed: %v", err)
	}
	if len(outages) != 1 {
		t.Fatalf("expected 1 outage, got %d", len(outages))
	}
	if outages[0].Status != "degraded" || outages[0].Reason != "High packet loss: 33%" {
		t.Fatalf("unexpected outage: %+v", outages[0])
	}
	if !outages[0].EndTime.IsZero() {
		t.Fatalf("expected end time zero for active outage")
	}

	// Resolve outage
	if err := db.RecordOutageEnd(id, t2); err != nil {
		t.Fatalf("RecordOutageEnd failed: %v", err)
	}

	outages, err = db.GetRecentOutages(10)
	if err != nil {
		t.Fatalf("GetRecentOutages failed: %v", err)
	}
	if len(outages) != 1 {
		t.Fatalf("expected 1 outage, got %d", len(outages))
	}
	if outages[0].DurationSeconds <= 0 {
		t.Fatalf("expected positive duration, got %v", outages[0].DurationSeconds)
	}
	if !outages[0].EndTime.Equal(t2) {
		t.Fatalf("expected end time %v, got %v", t2, outages[0].EndTime)
	}
}

func TestTSDB_DeviceAndOverviewUsage(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "usage.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()
	db.SetSampleInterval(15 * time.Second)

	now := time.Now().Truncate(time.Second)
	samples := []Sample{
		{Metric: "traffic_bytes_rate", Labels: map[string]string{"direction": "ingress"}, Timestamp: now.Add(-30 * time.Second), Value: 200},
		{Metric: "traffic_bytes_rate", Labels: map[string]string{"direction": "egress"}, Timestamp: now.Add(-30 * time.Second), Value: 100},
		{Metric: "wan_traffic_bytes_rate", Labels: map[string]string{"direction": "ingress"}, Timestamp: now.Add(-30 * time.Second), Value: 150},
		{Metric: "wan_traffic_bytes_rate", Labels: map[string]string{"direction": "egress"}, Timestamp: now.Add(-30 * time.Second), Value: 80},
		{Metric: "lan_traffic_bytes_rate", Labels: map[string]string{"direction": "ingress"}, Timestamp: now.Add(-30 * time.Second), Value: 50},
		{Metric: "lan_traffic_bytes_rate", Labels: map[string]string{"direction": "egress"}, Timestamp: now.Add(-30 * time.Second), Value: 20},
		{Metric: "device_traffic_bytes_rate", Labels: map[string]string{"ip": "10.100.1.5", "direction": "ingress"}, Timestamp: now.Add(-30 * time.Second), Value: 200},
		{Metric: "device_traffic_bytes_rate", Labels: map[string]string{"ip": "10.100.1.5", "direction": "egress"}, Timestamp: now.Add(-30 * time.Second), Value: 100},
		{Metric: "device_wan_bytes_rate", Labels: map[string]string{"ip": "10.100.1.5", "direction": "ingress"}, Timestamp: now.Add(-30 * time.Second), Value: 150},
		{Metric: "device_wan_bytes_rate", Labels: map[string]string{"ip": "10.100.1.5", "direction": "egress"}, Timestamp: now.Add(-30 * time.Second), Value: 80},
		{Metric: "device_protocol_bytes_rate", Labels: map[string]string{"ip": "10.100.1.5", "protocol": "TCP", "direction": "ingress"}, Timestamp: now.Add(-30 * time.Second), Value: 120},
		{Metric: "device_peer_bytes_rate", Labels: map[string]string{"ip": "10.100.1.5", "peer_ip": "10.100.1.1", "direction": "ingress"}, Timestamp: now.Add(-30 * time.Second), Value: 50},
	}

	if err := db.InsertSamples(samples); err != nil {
		t.Fatalf("InsertSamples failed: %v", err)
	}

	fromUnix := now.Add(-60 * time.Second).Unix()
	toUnix := now.Unix()

	ov, err := db.GetOverviewUsageByPeriod(fromUnix, toUnix)
	if err != nil {
		t.Fatalf("GetOverviewUsageByPeriod failed: %v", err)
	}
	// Value 200 * 15s = 3000 bytes
	if ov.TotalDownloadBytes != 3000 || ov.TotalUploadBytes != 1500 {
		t.Fatalf("unexpected total bytes: dl=%d, ul=%d", ov.TotalDownloadBytes, ov.TotalUploadBytes)
	}
	if ov.WanDownloadBytes != 2250 || ov.WanUploadBytes != 1200 {
		t.Fatalf("unexpected wan bytes: dl=%d, ul=%d", ov.WanDownloadBytes, ov.WanUploadBytes)
	}
	if ov.LanDownloadBytes != 750 || ov.LanUploadBytes != 300 {
		t.Fatalf("unexpected lan bytes: dl=%d, ul=%d", ov.LanDownloadBytes, ov.LanUploadBytes)
	}

	devs, err := db.GetDeviceUsageByPeriod(fromUnix, toUnix)
	if err != nil {
		t.Fatalf("GetDeviceUsageByPeriod failed: %v", err)
	}
	d5, ok := devs["10.100.1.5"]
	if !ok {
		t.Fatalf("expected usage for 10.100.1.5")
	}
	if d5.DownloadBytes != 3000 || d5.UploadBytes != 1500 {
		t.Fatalf("unexpected device total: dl=%d, ul=%d", d5.DownloadBytes, d5.UploadBytes)
	}
	if d5.WanDownloadBytes != 2250 || d5.WanUploadBytes != 1200 {
		t.Fatalf("unexpected device wan: dl=%d, ul=%d", d5.WanDownloadBytes, d5.WanUploadBytes)
	}
	if d5.Protocols == nil || d5.Protocols["TCP"] == nil || d5.Protocols["TCP"].DownloadBytes != 1800 {
		t.Fatalf("unexpected proto usage: %+v", d5.Protocols)
	}
	if d5.Peers == nil || d5.Peers["10.100.1.1"] == nil || d5.Peers["10.100.1.1"].BytesReceived != 750 {
		t.Fatalf("unexpected peer usage: %+v", d5.Peers)
	}
}

func TestDB_DDNSHistory(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	now := time.Now().Truncate(time.Second)
	id1, err := db.RecordDDNSEvent(now.Add(-2*time.Minute), "cloudflare", "198.51.100.1", "", "success", "Updated 2 records")
	if err != nil {
		t.Fatalf("RecordDDNSEvent failed: %v", err)
	}
	if id1 <= 0 {
		t.Errorf("expected valid id, got %d", id1)
	}

	id2, err := db.RecordDDNSEvent(now, "cloudflare", "198.51.100.2", "2001:db8::1", "failure", "API error: unauthorized")
	if err != nil {
		t.Fatalf("RecordDDNSEvent failed: %v", err)
	}
	if id2 <= id1 {
		t.Errorf("expected id2 > id1, got id1=%d, id2=%d", id1, id2)
	}

	history, err := db.GetRecentDDNSHistory(10)
	if err != nil {
		t.Fatalf("GetRecentDDNSHistory failed: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("expected 2 history events, got %d", len(history))
	}

	// Should be ordered DESC by timestamp
	if history[0].ID != id2 || history[0].Status != "failure" || history[0].IPv4 != "198.51.100.2" || history[0].IPv6 != "2001:db8::1" {
		t.Errorf("unexpected event 0: %+v", history[0])
	}
	if history[1].ID != id1 || history[1].Status != "success" || history[1].IPv4 != "198.51.100.1" || history[1].IPv6 != "" {
		t.Errorf("unexpected event 1: %+v", history[1])
	}
}

func TestDB_MemoryPoolFKsAndRetention(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	// Foreign keys must be enforced.
	var fk int
	if err := db.readDB.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("expected foreign_keys=1, got %d (err=%v)", fk, err)
	}

	// Control characters in labels must remain valid JSON.
	now := time.Now()
	if err := db.InsertSamples([]Sample{{
		Metric:    MetricDeviceTrafficBytesRate,
		Labels:    map[string]string{"ip": "10.0.0.1", "note": "a\nb\tc"},
		Timestamp: now.Add(-10 * 24 * time.Hour),
		Value:     42,
	}}); err != nil {
		t.Fatalf("InsertSamples failed: %v", err)
	}
	// Duplicate (series_id, timestamp) must upsert cleanly instead of failing or double-counting.
	if err := db.InsertSamples([]Sample{{
		Metric:    MetricDeviceTrafficBytesRate,
		Labels:    map[string]string{"ip": "10.0.0.1", "note": "a\nb\tc"},
		Timestamp: now.Add(-10 * 24 * time.Hour),
		Value:     100,
	}}); err != nil {
		t.Fatalf("InsertSamples duplicate failed: %v", err)
	}

	// Retention purges expired samples AND orphan series + cache entries.
	deleted, err := db.PurgeOlderThan(7 * 24 * time.Hour)
	if err != nil {
		t.Fatalf("PurgeOlderThan failed: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("expected 1 deleted sample, got %d", deleted)
	}
	var seriesCount int
	if err := db.readDB.QueryRow("SELECT COUNT(*) FROM series").Scan(&seriesCount); err != nil || seriesCount != 0 {
		t.Fatalf("expected 0 orphan series after purge, got %d (err=%v)", seriesCount, err)
	}

	// Concurrent reads/writes on :memory: must not hit "no such table" or race.
	errCh := make(chan error, 8)
	for i := range 4 {
		go func(idx int) {
			for j := range 10 {
				if err := db.InsertSamples([]Sample{{
					Metric:    MetricTrafficBytesRate,
					Labels:    map[string]string{"direction": "ingress"},
					Timestamp: now.Add(time.Duration(idx*100+j) * time.Second),
					Value:     float64(j + 1),
				}}); err != nil {
					errCh <- err
					return
				}
			}
			errCh <- nil
		}(i)
		go func() {
			for range 10 {
				if _, err := db.GetOverviewUsageByPeriod(now.Unix()-60, now.Unix()+600); err != nil {
					errCh <- err
					return
				}
				if _, err := db.GetDeviceUsageByPeriod(now.Unix()-60, now.Unix()+600); err != nil {
					errCh <- err
					return
				}
			}
			errCh <- nil
		}()
	}
	for range 8 {
		if err := <-errCh; err != nil {
			t.Fatalf("concurrent op failed: %v", err)
		}
	}
}


func TestTSDB_Migration00002BackfillAndReadOnlyPool(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "v1.db")

	// Bootstrap a v1 schema manually with goose_db_version = 1.
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw v1 db: %v", err)
	}
	v1SQL, err := migrationFS.ReadFile("migrations/00001_init_tsdb.sql")
	if err != nil {
		raw.Close()
		t.Fatalf("read v1 sql: %v", err)
	}
	upSQL, _, _ := strings.Cut(string(v1SQL), "-- +goose Down")
	upSQL = strings.ReplaceAll(upSQL, "-- +goose Up", "")
	if _, err := raw.Exec(upSQL); err != nil {
		raw.Close()
		t.Fatalf("apply v1 schema: %v", err)
	}
	if _, err := raw.Exec(`CREATE TABLE goose_db_version (id INTEGER PRIMARY KEY AUTOINCREMENT, version_id INTEGER NOT NULL, is_applied INTEGER NOT NULL, tstamp TIMESTAMP DEFAULT (datetime('now'))); INSERT INTO goose_db_version(version_id, is_applied) VALUES (0, 1), (1, 1);`); err != nil {
		raw.Close()
		t.Fatalf("seed goose version: %v", err)
	}
	baseTS := int64(1700000000 - (1700000000 % 3600))
	if _, err := raw.Exec(`INSERT INTO series(id, name, labels_json) VALUES (1, 'device_wan_bytes_rate', '{"direction":"ingress","ip":"10.100.1.9"}')`); err != nil {
		raw.Close()
		t.Fatalf("seed series: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO samples(series_id, timestamp, value) VALUES (1, ?, 100), (1, ?, 300), (1, ?, 500)`, baseTS+15, baseTS+30, baseTS+315); err != nil {
		raw.Close()
		t.Fatalf("seed samples: %v", err)
	}
	raw.Close()

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open (migrating v1->v2) failed: %v", err)
	}
	defer db.Close()

	var qo int
	if err := db.readDB.QueryRow("PRAGMA query_only").Scan(&qo); err != nil || qo != 1 {
		t.Fatalf("expected readDB query_only=1, got %d (err=%v)", qo, err)
	}

	var idxCount int
	if err := db.readDB.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_samples_timestamp'").Scan(&idxCount); err != nil || idxCount != 0 {
		t.Fatalf("expected idx_samples_timestamp dropped, got %d (err=%v)", idxCount, err)
	}

	var sum5, min5, max5 float64
	var cnt5 int
	if err := db.readDB.QueryRow("SELECT sum_val, count_val, min_val, max_val FROM samples_5m WHERE series_id = 1 AND bucket = ?", baseTS).Scan(&sum5, &cnt5, &min5, &max5); err != nil {
		t.Fatalf("query samples_5m bucket 0: %v", err)
	}
	if sum5 != 400 || cnt5 != 2 || min5 != 100 || max5 != 300 {
		t.Fatalf("unexpected 5m rollup: sum=%v cnt=%d min=%v max=%v", sum5, cnt5, min5, max5)
	}

	var sum1h, min1h, max1h float64
	var cnt1h int
	if err := db.readDB.QueryRow("SELECT sum_val, count_val, min_val, max_val FROM samples_1h WHERE series_id = 1 AND bucket = ?", baseTS).Scan(&sum1h, &cnt1h, &min1h, &max1h); err != nil {
		t.Fatalf("query samples_1h: %v", err)
	}
	if sum1h != 900 || cnt1h != 3 || min1h != 100 || max1h != 500 {
		t.Fatalf("unexpected 1h rollup: sum=%v cnt=%d min=%v max=%v", sum1h, cnt1h, min1h, max1h)
	}
}

func TestTSDB_RollupExactnessDuplicateAndOutOfOrder(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	base := time.Unix(1700000000-(1700000000%3600), 0)
	labels := map[string]string{"ip": "10.100.1.20", "direction": "ingress"}

	if err := db.InsertSamples([]Sample{
		{Metric: MetricDeviceWanBytesRate, Labels: labels, Timestamp: base.Add(15 * time.Second), Value: 100},
		{Metric: MetricDeviceWanBytesRate, Labels: labels, Timestamp: base.Add(30 * time.Second), Value: 200},
	}); err != nil {
		t.Fatalf("initial insert: %v", err)
	}
	// Duplicate replacement of base+15s (100 -> 500) + out-of-order insert at base+5s (50).
	if err := db.InsertSamples([]Sample{
		{Metric: MetricDeviceWanBytesRate, Labels: labels, Timestamp: base.Add(15 * time.Second), Value: 500},
		{Metric: MetricDeviceWanBytesRate, Labels: labels, Timestamp: base.Add(5 * time.Second), Value: 50},
	}); err != nil {
		t.Fatalf("dup/ooo insert: %v", err)
	}

	for _, tbl := range []string{"samples_5m", "samples_1h"} {
		var sum, mn, mx float64
		var cnt int
		if err := db.readDB.QueryRow("SELECT sum_val, count_val, min_val, max_val FROM "+tbl+" WHERE bucket = ?", base.Unix()).Scan(&sum, &cnt, &mn, &mx); err != nil {
			t.Fatalf("query %s: %v", tbl, err)
		}
		if sum != 750 || cnt != 3 || mn != 50 || mx != 500 {
			t.Errorf("%s mismatch: got sum=%v cnt=%d min=%v max=%v, want sum=750 cnt=3 min=50 max=500", tbl, sum, cnt, mn, mx)
		}
	}
}

func TestTSDB_TieredRetentionAndSummaryDetailUsage(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()
	db.SetSampleInterval(15 * time.Second)

	now := time.Now().Truncate(time.Hour)
	old := now.Add(-3 * 24 * time.Hour)
	recent := now.Add(-15 * time.Minute)
	ip := "10.100.1.42"

	samples := []Sample{
		{Metric: MetricDeviceWanBytesRate, Labels: map[string]string{"ip": ip, "direction": "ingress"}, Timestamp: old, Value: 100},
		{Metric: MetricDeviceProtocolBytesRate, Labels: map[string]string{"ip": ip, "protocol": "TCP", "direction": "ingress"}, Timestamp: old, Value: 80},
		{Metric: MetricDevicePeerBytesRate, Labels: map[string]string{"ip": ip, "peer_ip": "10.100.1.1", "direction": "egress"}, Timestamp: old, Value: 20},
		{Metric: MetricDeviceWanBytesRate, Labels: map[string]string{"ip": ip, "direction": "ingress"}, Timestamp: recent, Value: 200},
		{Metric: MetricDeviceProtocolBytesRate, Labels: map[string]string{"ip": ip, "protocol": "TCP", "direction": "ingress"}, Timestamp: recent, Value: 120},
	}
	if err := db.InsertSamples(samples); err != nil {
		t.Fatalf("InsertSamples: %v", err)
	}

	// Retention 7d should delete raw rows >24h old (3 rows) while keeping rollups.
	deleted, err := db.PurgeOlderThan(7 * 24 * time.Hour)
	if err != nil {
		t.Fatalf("PurgeOlderThan(7d): %v", err)
	}
	if deleted != 3 {
		t.Fatalf("expected 3 old raw samples purged, got %d", deleted)
	}

	// 7d summary excludes protocols & peers.
	sumMap, err := db.GetDeviceSummaryUsageByPeriod(old.Add(-time.Hour).Unix(), now.Unix())
	if err != nil {
		t.Fatalf("GetDeviceSummaryUsageByPeriod: %v", err)
	}
	s := sumMap[ip]
	if s == nil || s.WanDownloadBytes != 4500 {
		t.Fatalf("expected WanDownloadBytes=4500 (300*15s), got %+v", s)
	}
	if len(s.Protocols) != 0 || len(s.Peers) != 0 {
		t.Errorf("summary usage should omit protocols/peers, got %+v", s)
	}

	// 7d detail includes protocols & peers.
	det, err := db.GetDeviceDetailUsageByPeriod(ip, old.Add(-time.Hour).Unix(), now.Unix())
	if err != nil {
		t.Fatalf("GetDeviceDetailUsageByPeriod: %v", err)
	}
	if det == nil || det.WanDownloadBytes != 4500 {
		t.Fatalf("expected detail WanDownloadBytes=4500, got %+v", det)
	}
	if det.Protocols["TCP"] == nil || det.Protocols["TCP"].DownloadBytes != 3000 {
		t.Errorf("unexpected TCP protocol usage: %+v", det.Protocols)
	}
	if det.Peers["10.100.1.1"] == nil || det.Peers["10.100.1.1"].BytesSent != 300 {
		t.Errorf("unexpected peer usage: %+v", det.Peers)
	}

	// QueryRanges falls back to samples_5m for >24h window even when stepSeconds < 300.
	qr, err := db.QueryRanges([]TimeSeriesQuerySpec{{MetricName: MetricDeviceWanBytesRate, MatchLabels: map[string]string{"ip": ip}}}, old.Add(-time.Hour), now, 60)
	if err != nil {
		t.Fatalf("QueryRanges fallback: %v", err)
	}
	if len(qr) != 1 || len(qr[0].Points) < 2 {
		t.Fatalf("expected >=2 rollup points from samples_5m fallback, got %+v", qr)
	}

	// QueryRanges on 1h step reads samples_1h.
	qr1h, err := db.QueryRanges([]TimeSeriesQuerySpec{{MetricName: MetricDeviceWanBytesRate, MatchLabels: map[string]string{"ip": ip}}}, old.Add(-time.Hour), now, 3600)
	if err != nil {
		t.Fatalf("QueryRanges 1h: %v", err)
	}
	if len(qr1h) != 1 || len(qr1h[0].Points) < 2 {
		t.Fatalf("expected >=2 points from samples_1h, got %+v", qr1h)
	}
}

func TestTSDB_OverrideExpiryCache(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	now := time.Now()
	if db.HasExpiredOverrides(now) {
		t.Fatalf("expected no expired overrides initially")
	}

	if _, err := db.CreateOverride(DeviceOverride{
		MAC:       "aa:bb:cc:dd:ee:01",
		Tag:       "paused",
		Action:    "add",
		ExpiresAt: now.Add(time.Minute),
	}); err != nil {
		t.Fatalf("CreateOverride: %v", err)
	}
	if db.HasExpiredOverrides(now) {
		t.Errorf("expected not expired at now")
	}
	if !db.HasExpiredOverrides(now.Add(2 * time.Minute)) {
		t.Errorf("expected expired at now+2m")
	}
	n, err := db.PurgeExpiredOverrides(now.Add(2 * time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("expected 1 purged override, got %d (err=%v)", n, err)
	}
	if db.HasExpiredOverrides(now.Add(2 * time.Minute)) {
		t.Errorf("expected no expired overrides after purge")
	}
}
