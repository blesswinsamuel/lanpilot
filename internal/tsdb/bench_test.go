package tsdb

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func seedBenchDB(b *testing.B) (*DB, int64, int64) {
	b.Helper()
	dbPath := filepath.Join(b.TempDir(), "bench.db")
	db, err := Open(dbPath)
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	b.Cleanup(func() { _ = db.Close() })

	// 50 devices x (wan/lan/total x 2 + 2 protos x 2 + 2 peers x 2) = 700 series
	now := time.Now().Truncate(time.Hour)
	start := now.Add(-7 * 24 * time.Hour)

	tx, err := db.writeDB.Begin()
	if err != nil {
		b.Fatalf("begin seed: %v", err)
	}
	stmtS, _ := tx.Prepare("INSERT INTO series(name, labels_json) VALUES(?, ?)")
	stmt5, _ := tx.Prepare("INSERT INTO samples_5m(series_id, bucket, sum_val, count_val, min_val, max_val) VALUES(?, ?, ?, 20, 50, 150)")
	stmt1, _ := tx.Prepare("INSERT INTO samples_1h(series_id, bucket, sum_val, count_val, min_val, max_val) VALUES(?, ?, ?, 240, 50, 150)")

	var ids []int64
	id := int64(1)
	addSeries := func(name, lbl string) {
		if _, err := stmtS.Exec(name, lbl); err != nil {
			b.Fatalf("seed series: %v", err)
		}
		ids = append(ids, id)
		id++
	}
	for i := 1; i <= 50; i++ {
		ip := fmt.Sprintf("10.100.10.%d", i)
		for _, m := range []string{MetricDeviceTrafficBytesRate, MetricDeviceWanBytesRate, MetricDeviceLanBytesRate} {
			for _, d := range []string{"ingress", "egress"} {
				addSeries(m, fmt.Sprintf(`{"direction":"%s","ip":"%s"}`, d, ip))
			}
		}
		for _, p := range []string{"TCP", "UDP"} {
			for _, d := range []string{"ingress", "egress"} {
				addSeries(MetricDeviceProtocolBytesRate, fmt.Sprintf(`{"direction":"%s","ip":"%s","protocol":"%s"}`, d, ip, p))
			}
		}
		for j := 1; j <= 2; j++ {
			peer := fmt.Sprintf("10.100.10.%d", (i+j)%50+1)
			for _, d := range []string{"ingress", "egress"} {
				addSeries(MetricDevicePeerBytesRate, fmt.Sprintf(`{"direction":"%s","ip":"%s","peer_ip":"%s"}`, d, ip, peer))
			}
		}
	}

	// Seed 168 hourly buckets across 7 days and 288 5m buckets for the last 24h.
	for _, sID := range ids {
		for h := range 168 {
			_, _ = stmt1.Exec(sID, start.Unix()+int64(h)*3600, 24000.0)
		}
		dayStart := now.Add(-24 * time.Hour).Unix()
		for k := range 288 {
			_, _ = stmt5.Exec(sID, dayStart+int64(k)*300, 2000.0)
		}
	}
	stmtS.Close()
	stmt5.Close()
	stmt1.Close()
	if err := tx.Commit(); err != nil {
		b.Fatalf("commit seed: %v", err)
	}
	if err := db.loadSeriesCache(); err != nil {
		b.Fatalf("reload cache: %v", err)
	}
	return db, start.Unix(), now.Unix()
}

func BenchmarkTSDB_DeviceSummaryUsage7d(b *testing.B) {
	db, from, to := seedBenchDB(b)
	b.ResetTimer()
	b.ReportAllocs()
	for range b.N {
		if _, err := db.calculateDeviceUsage(from, to, false, ""); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTSDB_DeviceDetailUsage7d(b *testing.B) {
	db, from, to := seedBenchDB(b)
	b.ResetTimer()
	b.ReportAllocs()
	for range b.N {
		if _, err := db.calculateDeviceUsage(from, to, true, "10.100.10.1"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTSDB_QueryRanges7d(b *testing.B) {
	db, from, to := seedBenchDB(b)
	fromT, toT := time.Unix(from, 0), time.Unix(to, 0)
	queries := []TimeSeriesQuerySpec{
		{MetricName: MetricDeviceWanBytesRate, MatchLabels: map[string]string{"ip": "10.100.10.1", "direction": "ingress"}},
		{MetricName: MetricDeviceWanBytesRate, MatchLabels: map[string]string{"ip": "10.100.10.1", "direction": "egress"}},
	}
	b.ResetTimer()
	b.ReportAllocs()
	for range b.N {
		if _, err := db.QueryRanges(queries, fromT, toT, 3600); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTSDB_InsertSamples(b *testing.B) {
	dbPath := filepath.Join(b.TempDir(), "ins.db")
	db, err := Open(dbPath)
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	defer db.Close()

	base := time.Now().Truncate(time.Hour)
	batch := make([]Sample, 100)
	for i := range batch {
		batch[i] = Sample{
			Metric: MetricDeviceWanBytesRate,
			Labels: map[string]string{"ip": fmt.Sprintf("10.100.1.%d", i+1), "direction": "ingress"},
			Value:  float64(i * 10),
		}
	}
	b.ResetTimer()
	b.ReportAllocs()
	for n := range b.N {
		ts := base.Add(time.Duration(n*15) * time.Second)
		for i := range batch {
			batch[i].Timestamp = ts
		}
		if err := db.InsertSamples(batch); err != nil {
			b.Fatal(err)
		}
	}
}
