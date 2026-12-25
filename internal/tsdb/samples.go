package tsdb

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	sqlInChunkSize   = 500
	maxUsageCache    = 64
	maxDetailCache   = 128
	bucket5mSeconds  = int64(300)
	bucket1hSeconds  = int64(3600)
	rawQueryMargin   = int64(60)
	rawUsageMaxAge   = 23 * time.Hour
)

func (d *DB) InsertSamples(samples []Sample) error {
	if len(samples) == 0 {
		return nil
	}

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.writeDB.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	type pendingSeries struct {
		key  string
		id   int64
		meta seriesMetaInfo
	}
	var newSeries []pendingSeries
	localCache := make(map[string]int64)

	resolveSeriesID := func(metric string, labels map[string]string) (int64, error) {
		lblStr := canonicalLabels(labels)
		cacheKey := metric + ":" + lblStr

		if id, ok := localCache[cacheKey]; ok {
			return id, nil
		}
		d.cacheMu.RLock()
		id, ok := d.seriesCache[cacheKey]
		d.cacheMu.RUnlock()
		if ok {
			localCache[cacheKey] = id
			return id, nil
		}

		// Upsert inside the transaction so rollback leaves no orphan series or stale cache entries.
		if _, err := tx.Exec("INSERT OR IGNORE INTO series(name, labels_json) VALUES(?, ?)", metric, lblStr); err != nil {
			return 0, fmt.Errorf("insert series: %w", err)
		}
		if err := tx.QueryRow("SELECT id FROM series WHERE name = ? AND labels_json = ?", metric, lblStr).Scan(&id); err != nil {
			return 0, fmt.Errorf("query series id: %w", err)
		}

		localCache[cacheKey] = id
		copied := cloneLabels(labels)
		newSeries = append(newSeries, pendingSeries{
			key: cacheKey,
			id:  id,
			meta: seriesMetaInfo{
				Name:      metric,
				Labels:    copied,
				IP:        copied["ip"],
				Direction: copied["direction"],
				Protocol:  copied["protocol"],
				PeerIP:    copied["peer_ip"],
			},
		})
		return id, nil
	}

	stmtRaw, err := tx.Prepare("INSERT OR REPLACE INTO samples(series_id, timestamp, value) VALUES(?, ?, ?)")
	if err != nil {
		return fmt.Errorf("prepare raw insert: %w", err)
	}
	defer stmtRaw.Close()

	stmt5m, err := tx.Prepare(`
		INSERT INTO samples_5m(series_id, bucket, sum_val, count_val, min_val, max_val)
		VALUES(?, ?, ?, 1, ?, ?)
		ON CONFLICT(series_id, bucket) DO UPDATE SET
			sum_val = sum_val + excluded.sum_val,
			count_val = count_val + 1,
			min_val = MIN(min_val, excluded.min_val),
			max_val = MAX(max_val, excluded.max_val)
	`)
	if err != nil {
		return fmt.Errorf("prepare 5m insert: %w", err)
	}
	defer stmt5m.Close()

	stmt1h, err := tx.Prepare(`
		INSERT INTO samples_1h(series_id, bucket, sum_val, count_val, min_val, max_val)
		VALUES(?, ?, ?, 1, ?, ?)
		ON CONFLICT(series_id, bucket) DO UPDATE SET
			sum_val = sum_val + excluded.sum_val,
			count_val = count_val + 1,
			min_val = MIN(min_val, excluded.min_val),
			max_val = MAX(max_val, excluded.max_val)
	`)
	if err != nil {
		return fmt.Errorf("prepare 1h insert: %w", err)
	}
	defer stmt1h.Close()

	// Lazy-prepared statements used only on duplicate/out-of-order writes.
	var stmtCheck *sql.Stmt
	var stmtRecomp5m *sql.Stmt
	var stmtRecomp1h *sql.Stmt
	defer func() {
		if stmtCheck != nil {
			stmtCheck.Close()
		}
		if stmtRecomp5m != nil {
			stmtRecomp5m.Close()
		}
		if stmtRecomp1h != nil {
			stmtRecomp1h.Close()
		}
	}()

	pendingMaxTS := make(map[int64]int64)

	for _, s := range samples {
		seriesID, err := resolveSeriesID(s.Metric, s.Labels)
		if err != nil {
			return err
		}
		ts := s.Timestamp.Unix()
		val := s.Value
		b5 := (ts / bucket5mSeconds) * bucket5mSeconds
		b1h := (ts / bucket1hSeconds) * bucket1hSeconds

		lastTS, hasLast := pendingMaxTS[seriesID]
		if !hasLast {
			lastTS, hasLast = d.lastSampleTS[seriesID]
		}

		if !hasLast || ts > lastTS {
			if _, err := stmtRaw.Exec(seriesID, ts, val); err != nil {
				return fmt.Errorf("exec raw insert: %w", err)
			}
			if _, err := stmt5m.Exec(seriesID, b5, val, val, val); err != nil {
				return fmt.Errorf("exec 5m upsert: %w", err)
			}
			if _, err := stmt1h.Exec(seriesID, b1h, val, val, val); err != nil {
				return fmt.Errorf("exec 1h upsert: %w", err)
			}
			pendingMaxTS[seriesID] = ts
			continue
		}

		// Slow path: duplicate or out-of-order timestamp.
		if stmtCheck == nil {
			stmtCheck, err = tx.Prepare("SELECT value FROM samples WHERE series_id = ? AND timestamp = ?")
			if err != nil {
				return fmt.Errorf("prepare check existing: %w", err)
			}
		}
		var prevVal float64
		checkErr := stmtCheck.QueryRow(seriesID, ts).Scan(&prevVal)
		if checkErr != nil && !errors.Is(checkErr, sql.ErrNoRows) {
			return fmt.Errorf("check existing sample: %w", checkErr)
		}

		if _, err := stmtRaw.Exec(seriesID, ts, val); err != nil {
			return fmt.Errorf("exec raw replace: %w", err)
		}

		if errors.Is(checkErr, sql.ErrNoRows) {
			// Out-of-order new point: additive rollup update is exact.
			if _, err := stmt5m.Exec(seriesID, b5, val, val, val); err != nil {
				return fmt.Errorf("exec 5m upsert (ooo): %w", err)
			}
			if _, err := stmt1h.Exec(seriesID, b1h, val, val, val); err != nil {
				return fmt.Errorf("exec 1h upsert (ooo): %w", err)
			}
			continue
		}

		// Duplicate timestamp replacement: recompute affected 5m and 1h buckets cleanly.
		if stmtRecomp5m == nil {
			stmtRecomp5m, err = tx.Prepare(`
				INSERT OR REPLACE INTO samples_5m(series_id, bucket, sum_val, count_val, min_val, max_val)
				SELECT series_id, ?, SUM(value), COUNT(*), MIN(value), MAX(value)
				FROM samples
				WHERE series_id = ? AND timestamp >= ? AND timestamp < ?
				GROUP BY series_id
			`)
			if err != nil {
				return fmt.Errorf("prepare recompute 5m: %w", err)
			}
			stmtRecomp1h, err = tx.Prepare(`
				INSERT OR REPLACE INTO samples_1h(series_id, bucket, sum_val, count_val, min_val, max_val)
				SELECT series_id, ?, SUM(sum_val), SUM(count_val), MIN(min_val), MAX(max_val)
				FROM samples_5m
				WHERE series_id = ? AND bucket >= ? AND bucket < ?
				GROUP BY series_id
			`)
			if err != nil {
				return fmt.Errorf("prepare recompute 1h: %w", err)
			}
		}
		if _, err := stmtRecomp5m.Exec(b5, seriesID, b5, b5+bucket5mSeconds); err != nil {
			return fmt.Errorf("recompute 5m bucket: %w", err)
		}
		if _, err := stmtRecomp1h.Exec(b1h, seriesID, b1h, b1h+bucket1hSeconds); err != nil {
			return fmt.Errorf("recompute 1h bucket: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit samples: %w", err)
	}

	if len(newSeries) > 0 {
		d.cacheMu.Lock()
		for _, ns := range newSeries {
			d.seriesCache[ns.key] = ns.id
			d.seriesMeta[ns.id] = ns.meta
		}
		d.cacheMu.Unlock()
	}
	for sID, ts := range pendingMaxTS {
		if ts > d.lastSampleTS[sID] {
			d.lastSampleTS[sID] = ts
		}
	}
	d.usageGen.Add(1)

	return nil
}

func normalizeStepSeconds(from, to time.Time, stepSeconds int) int {
	if stepSeconds <= 0 {
		span := to.Sub(from)
		switch {
		case span <= 15*time.Minute:
			return 5
		case span <= 1*time.Hour:
			return 15
		case span <= 6*time.Hour:
			return 60
		default:
			return 300
		}
	}
	return stepSeconds
}

func (d *DB) QueryRanges(queries []TimeSeriesQuerySpec, from, to time.Time, stepSeconds int) ([]TimeSeriesResult, error) {
	if len(queries) == 0 {
		return nil, nil
	}

	stepSeconds = normalizeStepSeconds(from, to, stepSeconds)
	fromUnix := from.Unix()
	toUnix := to.Unix()

	type matchedSeries struct {
		id     int64
		name   string
		labels map[string]string
	}
	var matched []matchedSeries

	// Match directly against the in-memory series metadata cache.
	d.cacheMu.RLock()
	for id, meta := range d.seriesMeta {
		for _, q := range queries {
			if q.MetricName != "" && q.MetricName != meta.Name {
				continue
			}
			ok := true
			for k, v := range q.MatchLabels {
				if meta.Labels[k] != v {
					ok = false
					break
				}
			}
			if ok {
				matched = append(matched, matchedSeries{
					id:     id,
					name:   meta.Name,
					labels: cloneLabels(meta.Labels),
				})
				break
			}
		}
	}
	d.cacheMu.RUnlock()

	if len(matched) == 0 {
		return nil, nil
	}

	seriesMap := make(map[int64]*TimeSeriesResult, len(matched))
	allIDs := make([]int64, len(matched))
	for i, s := range matched {
		allIDs[i] = s.id
		seriesMap[s.id] = &TimeSeriesResult{
			MetricName: s.name,
			Labels:     s.labels,
			Points:     make([]TimeSeriesPoint, 0),
		}
	}
	slices.Sort(allIDs)

	rawCutoff := time.Now().Unix() - int64(defaultRawRetention.Seconds()) + rawQueryMargin
	var table string
	var bucketWidth int64
	switch {
	case stepSeconds >= int(bucket1hSeconds) && stepSeconds%int(bucket1hSeconds) == 0:
		table = "samples_1h"
		bucketWidth = bucket1hSeconds
	case (stepSeconds >= int(bucket5mSeconds) && stepSeconds%int(bucket5mSeconds) == 0) || fromUnix < rawCutoff:
		table = "samples_5m"
		bucketWidth = bucket5mSeconds
	default:
		table = "samples"
	}

	for start := 0; start < len(allIDs); start += sqlInChunkSize {
		end := min(start+sqlInChunkSize, len(allIDs))
		chunk := allIDs[start:end]
		placeholders := make([]string, len(chunk))
		var q string
		var args []any

		if bucketWidth > 0 {
			outStep := max(stepSeconds, int(bucketWidth))
			qFrom := (fromUnix / bucketWidth) * bucketWidth
			args = make([]any, 0, 4+len(chunk))
			if outStep == int(bucketWidth) {
				for i, id := range chunk {
					placeholders[i] = "?"
					args = append(args, id)
				}
				args = append(args, qFrom, toUnix)
				q = fmt.Sprintf(`
					SELECT series_id, bucket, sum_val / count_val, min_val, max_val
					FROM %s
					WHERE series_id IN (%s) AND bucket >= ? AND bucket <= ?
					ORDER BY series_id, bucket ASC
				`, table, strings.Join(placeholders, ","))
			} else {
				args = append(args, outStep, outStep)
				for i, id := range chunk {
					placeholders[i] = "?"
					args = append(args, id)
				}
				args = append(args, qFrom, toUnix)
				q = fmt.Sprintf(`
					SELECT series_id,
					       (bucket / ?) * ? AS out_bucket,
					       SUM(sum_val) / SUM(count_val),
					       MIN(min_val),
					       MAX(max_val)
					FROM %s
					WHERE series_id IN (%s) AND bucket >= ? AND bucket <= ?
					GROUP BY series_id, out_bucket
					ORDER BY series_id, out_bucket ASC
				`, table, strings.Join(placeholders, ","))
			}
		} else {
			args = make([]any, 0, 4+len(chunk))
			args = append(args, stepSeconds, stepSeconds)
			for i, id := range chunk {
				placeholders[i] = "?"
				args = append(args, id)
			}
			args = append(args, fromUnix, toUnix)
			q = fmt.Sprintf(`
				SELECT series_id,
				       (timestamp / ?) * ? AS bucket,
				       AVG(value),
				       MIN(value),
				       MAX(value)
				FROM samples
				WHERE series_id IN (%s) AND timestamp >= ? AND timestamp <= ?
				GROUP BY series_id, bucket
				ORDER BY series_id, bucket ASC
			`, strings.Join(placeholders, ","))
		}

		rows, err := d.readDB.Query(q, args...)
		if err != nil {
			return nil, fmt.Errorf("query %s: %w", table, err)
		}
		for rows.Next() {
			var sID int64
			var p TimeSeriesPoint
			if err := rows.Scan(&sID, &p.TimestampUnix, &p.Value, &p.MinValue, &p.MaxValue); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan sample point: %w", err)
			}
			if res, ok := seriesMap[sID]; ok {
				res.Points = append(res.Points, p)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, fmt.Errorf("iterate sample points: %w", err)
		}
	}

	results := make([]TimeSeriesResult, 0, len(matched))
	for _, s := range matched {
		results = append(results, *seriesMap[s.id])
	}
	return results, nil
}

func (d *DB) QueryRange(metric string, matchLabels map[string]string, from, to time.Time, stepSeconds int) ([]TimeSeriesResult, error) {
	return d.QueryRanges([]TimeSeriesQuerySpec{{MetricName: metric, MatchLabels: matchLabels}}, from, to, stepSeconds)
}

func (d *DB) sumSeriesTable(table, col, tsCol string, ids []int64, fromUnix, toUnix int64, strictEnd bool, out map[int64]float64) error {
	if len(ids) == 0 || fromUnix > toUnix || (strictEnd && fromUnix >= toUnix) {
		return nil
	}
	endOp := "<="
	if strictEnd {
		endOp = "<"
	}

	for start := 0; start < len(ids); start += sqlInChunkSize {
		end := min(start+sqlInChunkSize, len(ids))
		chunk := ids[start:end]
		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)+2)
		for i, id := range chunk {
			placeholders[i] = "?"
			args = append(args, id)
		}
		args = append(args, fromUnix, toUnix)

		q := fmt.Sprintf(
			"SELECT series_id, SUM(%s) FROM %s WHERE series_id IN (%s) AND %s >= ? AND %s %s ? GROUP BY series_id",
			col, table, strings.Join(placeholders, ","), tsCol, tsCol, endOp,
		)
		rows, err := d.readDB.Query(q, args...)
		if err != nil {
			return fmt.Errorf("sum %s: %w", table, err)
		}
		for rows.Next() {
			var sID int64
			var sum sql.NullFloat64
			if err := rows.Scan(&sID, &sum); err != nil {
				rows.Close()
				return fmt.Errorf("scan sum %s: %w", table, err)
			}
			if sum.Valid && sum.Float64 > 0 {
				out[sID] += sum.Float64
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return fmt.Errorf("iterate sum %s: %w", table, err)
		}
	}
	return nil
}

// sumSeriesRange aggregates SUM(value) across [fromUnix, toUnix] using raw samples
// for <=1h recent windows, samples_5m for <=1d windows, and samples_1h + samples_5m edges for >1d.
func (d *DB) sumSeriesRange(ids []int64, fromUnix, toUnix int64) (map[int64]float64, error) {
	out := make(map[int64]float64, len(ids))
	if len(ids) == 0 || fromUnix > toUnix {
		return out, nil
	}
	slices.Sort(ids)

	span := toUnix - fromUnix
	if span <= bucket1hSeconds && fromUnix >= time.Now().Unix()-int64(rawUsageMaxAge.Seconds()) {
		if err := d.sumSeriesTable("samples", "value", "timestamp", ids, fromUnix, toUnix, false, out); err != nil {
			return nil, err
		}
		return out, nil
	}

	bFrom := (fromUnix / bucket5mSeconds) * bucket5mSeconds
	if span <= 86400 {
		if err := d.sumSeriesTable("samples_5m", "sum_val", "bucket", ids, bFrom, toUnix, false, out); err != nil {
			return nil, err
		}
		return out, nil
	}

	hStart := ((fromUnix + bucket1hSeconds - 1) / bucket1hSeconds) * bucket1hSeconds
	hEnd := (toUnix / bucket1hSeconds) * bucket1hSeconds
	if hStart < hEnd {
		if err := d.sumSeriesTable("samples_1h", "sum_val", "bucket", ids, hStart, hEnd, true, out); err != nil {
			return nil, err
		}
		if bFrom < hStart {
			if err := d.sumSeriesTable("samples_5m", "sum_val", "bucket", ids, bFrom, hStart, true, out); err != nil {
				return nil, err
			}
		}
		if err := d.sumSeriesTable("samples_5m", "sum_val", "bucket", ids, hEnd, toUnix, false, out); err != nil {
			return nil, err
		}
	} else {
		if err := d.sumSeriesTable("samples_5m", "sum_val", "bucket", ids, bFrom, toUnix, false, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

type ProtocolPeriodUsage struct {
	DownloadBytes uint64
	UploadBytes   uint64
}

type PeerPeriodUsage struct {
	BytesReceived uint64
	BytesSent     uint64
}

type DevicePeriodUsage struct {
	DownloadBytes    uint64
	UploadBytes      uint64
	WanDownloadBytes uint64
	WanUploadBytes   uint64
	LanDownloadBytes uint64
	LanUploadBytes   uint64
	Protocols        map[string]*ProtocolPeriodUsage
	Peers            map[string]*PeerPeriodUsage
}

type OverviewPeriodUsage struct {
	TotalDownloadBytes uint64
	TotalUploadBytes   uint64
	WanDownloadBytes   uint64
	WanUploadBytes     uint64
	LanDownloadBytes   uint64
	LanUploadBytes     uint64
}

func cloneDeviceUsage(u *DevicePeriodUsage) *DevicePeriodUsage {
	if u == nil {
		return nil
	}
	cp := &DevicePeriodUsage{
		DownloadBytes:    u.DownloadBytes,
		UploadBytes:      u.UploadBytes,
		WanDownloadBytes: u.WanDownloadBytes,
		WanUploadBytes:   u.WanUploadBytes,
		LanDownloadBytes: u.LanDownloadBytes,
		LanUploadBytes:   u.LanUploadBytes,
	}
	if len(u.Protocols) > 0 {
		cp.Protocols = make(map[string]*ProtocolPeriodUsage, len(u.Protocols))
		for k, v := range u.Protocols {
			vc := *v
			cp.Protocols[k] = &vc
		}
	}
	if len(u.Peers) > 0 {
		cp.Peers = make(map[string]*PeerPeriodUsage, len(u.Peers))
		for k, v := range u.Peers {
			vc := *v
			cp.Peers[k] = &vc
		}
	}
	return cp
}

func cloneDeviceUsageMap(src map[string]*DevicePeriodUsage) map[string]*DevicePeriodUsage {
	out := make(map[string]*DevicePeriodUsage, len(src))
	for ip, u := range src {
		if u == nil {
			continue
		}
		out[ip] = cloneDeviceUsage(u)
	}
	return out
}

func evictExpiredOrOldest[V any](m map[string]V, maxLen int, isExpired func(V) bool) {
	if len(m) < maxLen {
		return
	}
	for k, v := range m {
		if isExpired(v) {
			delete(m, k)
		}
	}
	if len(m) >= maxLen {
		target := len(m) / 4
		for k := range m {
			delete(m, k)
			target--
			if target <= 0 {
				break
			}
		}
	}
}

func (d *DB) isLiveWindow(toUnix int64) bool {
	diff := time.Now().Unix() - toUnix
	return diff >= -10 && diff <= 60
}

// GetDeviceSummaryUsageByPeriod returns WAN/LAN/total byte totals per device IP
// (omitting protocol and peer breakdowns for fast bulk listing).
func (d *DB) GetDeviceSummaryUsageByPeriod(fromUnix, toUnix int64) (map[string]*DevicePeriodUsage, error) {
	return d.getDeviceUsageCached(fromUnix, toUnix, false)
}

// GetDeviceUsageByPeriod returns full byte totals (including protocols and peers) per device IP.
func (d *DB) GetDeviceUsageByPeriod(fromUnix, toUnix int64) (map[string]*DevicePeriodUsage, error) {
	return d.getDeviceUsageCached(fromUnix, toUnix, true)
}

func (d *DB) getDeviceUsageCached(fromUnix, toUnix int64, includeDetails bool) (map[string]*DevicePeriodUsage, error) {
	isLive := d.isLiveWindow(toUnix)
	scope := "sum"
	if includeDetails {
		scope = "full"
	}
	var cacheKey string
	if isLive {
		cacheKey = fmt.Sprintf("%s:live:%d:%d", scope, toUnix-fromUnix, d.usageGen.Load())
	} else {
		cacheKey = fmt.Sprintf("%s:hist:%d:%d", scope, fromUnix, toUnix)
	}

	d.usageCacheMu.RLock()
	if cu, ok := d.usageCache[cacheKey]; ok && time.Now().Before(cu.expiry) {
		copied := cloneDeviceUsageMap(cu.data)
		d.usageCacheMu.RUnlock()
		return copied, nil
	}
	d.usageCacheMu.RUnlock()

	res, err, _ := d.usageSF.Do(cacheKey, func() (any, error) {
		d.usageCacheMu.RLock()
		if cu, ok := d.usageCache[cacheKey]; ok && time.Now().Before(cu.expiry) {
			copied := cloneDeviceUsageMap(cu.data)
			d.usageCacheMu.RUnlock()
			return copied, nil
		}
		d.usageCacheMu.RUnlock()

		usage, err := d.calculateDeviceUsage(fromUnix, toUnix, includeDetails, "")
		if err != nil {
			return nil, err
		}

		ttl := 15 * time.Second
		if !isLive {
			ttl = 5 * time.Minute
		}
		nowTime := time.Now()
		d.usageCacheMu.Lock()
		evictExpiredOrOldest(d.usageCache, maxUsageCache, func(c cachedUsage) bool {
			return !nowTime.Before(c.expiry)
		})
		d.usageCache[cacheKey] = cachedUsage{expiry: nowTime.Add(ttl), data: usage}
		d.usageCacheMu.Unlock()

		return cloneDeviceUsageMap(usage), nil
	})
	if err != nil {
		return nil, err
	}
	return res.(map[string]*DevicePeriodUsage), nil
}

// GetDeviceDetailUsageByPeriod returns full byte totals (including protocols and peers)
// for a single device IP.
func (d *DB) GetDeviceDetailUsageByPeriod(ip string, fromUnix, toUnix int64) (*DevicePeriodUsage, error) {
	if ip == "" {
		return nil, nil
	}
	isLive := d.isLiveWindow(toUnix)
	var cacheKey string
	if isLive {
		cacheKey = fmt.Sprintf("dev_live:%s:%d:%d", ip, toUnix-fromUnix, d.usageGen.Load())
	} else {
		cacheKey = fmt.Sprintf("dev_hist:%s:%d:%d", ip, fromUnix, toUnix)
	}

	d.detailCacheMu.RLock()
	if cu, ok := d.detailCache[cacheKey]; ok && time.Now().Before(cu.expiry) {
		copied := cloneDeviceUsage(cu.data)
		d.detailCacheMu.RUnlock()
		return copied, nil
	}
	d.detailCacheMu.RUnlock()

	res, err, _ := d.detailSF.Do(cacheKey, func() (any, error) {
		d.detailCacheMu.RLock()
		if cu, ok := d.detailCache[cacheKey]; ok && time.Now().Before(cu.expiry) {
			copied := cloneDeviceUsage(cu.data)
			d.detailCacheMu.RUnlock()
			return copied, nil
		}
		d.detailCacheMu.RUnlock()

		usageMap, err := d.calculateDeviceUsage(fromUnix, toUnix, true, ip)
		if err != nil {
			return nil, err
		}
		u := usageMap[ip]

		ttl := 15 * time.Second
		if !isLive {
			ttl = 5 * time.Minute
		}
		nowTime := time.Now()
		d.detailCacheMu.Lock()
		evictExpiredOrOldest(d.detailCache, maxDetailCache, func(c cachedDetailUsage) bool {
			return !nowTime.Before(c.expiry)
		})
		d.detailCache[cacheKey] = cachedDetailUsage{expiry: nowTime.Add(ttl), data: u}
		d.detailCacheMu.Unlock()

		return cloneDeviceUsage(u), nil
	})
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, nil
	}
	return res.(*DevicePeriodUsage), nil
}

func (d *DB) calculateDeviceUsage(fromUnix, toUnix int64, includeDetails bool, onlyIP string) (map[string]*DevicePeriodUsage, error) {
	var ids []int64
	metaByID := make(map[int64]seriesMetaInfo)

	d.cacheMu.RLock()
	for id, meta := range d.seriesMeta {
		if meta.IP == "" {
			continue
		}
		if onlyIP != "" && meta.IP != onlyIP {
			continue
		}
		switch meta.Name {
		case MetricDeviceTrafficBytesRate, MetricDeviceWanBytesRate, MetricDeviceLanBytesRate:
			ids = append(ids, id)
			metaByID[id] = meta
		case MetricDeviceProtocolBytesRate, MetricDevicePeerBytesRate:
			if includeDetails {
				ids = append(ids, id)
				metaByID[id] = meta
			}
		}
	}
	d.cacheMu.RUnlock()

	sums, err := d.sumSeriesRange(ids, fromUnix, toUnix)
	if err != nil {
		return nil, err
	}

	interval := d.sampleInterval()
	usage := make(map[string]*DevicePeriodUsage)

	for seriesID, sumRate := range sums {
		if sumRate <= 0 {
			continue
		}
		meta := metaByID[seriesID]
		u, exists := usage[meta.IP]
		if !exists {
			u = &DevicePeriodUsage{}
			usage[meta.IP] = u
		}

		b := uint64(sumRate * interval)
		switch meta.Name {
		case MetricDeviceTrafficBytesRate:
			if meta.Direction == "ingress" {
				u.DownloadBytes = b
			} else if meta.Direction == "egress" {
				u.UploadBytes = b
			}
		case MetricDeviceWanBytesRate:
			if meta.Direction == "ingress" {
				u.WanDownloadBytes = b
			} else if meta.Direction == "egress" {
				u.WanUploadBytes = b
			}
		case MetricDeviceLanBytesRate:
			if meta.Direction == "ingress" {
				u.LanDownloadBytes = b
			} else if meta.Direction == "egress" {
				u.LanUploadBytes = b
			}
		case MetricDeviceProtocolBytesRate:
			if meta.Protocol != "" {
				if u.Protocols == nil {
					u.Protocols = make(map[string]*ProtocolPeriodUsage)
				}
				pu, ok := u.Protocols[meta.Protocol]
				if !ok {
					pu = &ProtocolPeriodUsage{}
					u.Protocols[meta.Protocol] = pu
				}
				if meta.Direction == "ingress" {
					pu.DownloadBytes = b
				} else if meta.Direction == "egress" {
					pu.UploadBytes = b
				}
			}
		case MetricDevicePeerBytesRate:
			if meta.PeerIP != "" {
				if u.Peers == nil {
					u.Peers = make(map[string]*PeerPeriodUsage)
				}
				pu, ok := u.Peers[meta.PeerIP]
				if !ok {
					pu = &PeerPeriodUsage{}
					u.Peers[meta.PeerIP] = pu
				}
				if meta.Direction == "ingress" {
					pu.BytesReceived = b
				} else if meta.Direction == "egress" {
					pu.BytesSent = b
				}
			}
		}
	}
	return usage, nil
}

func (d *DB) GetOverviewUsageByPeriod(fromUnix, toUnix int64) (*OverviewPeriodUsage, error) {
	isLive := d.isLiveWindow(toUnix)
	var cacheKey string
	if isLive {
		cacheKey = fmt.Sprintf("ov_live:%d:%d", toUnix-fromUnix, d.usageGen.Load())
	} else {
		cacheKey = fmt.Sprintf("ov_hist:%d:%d", fromUnix, toUnix)
	}

	d.overviewCacheMu.RLock()
	if cu, ok := d.overviewCache[cacheKey]; ok && time.Now().Before(cu.expiry) {
		cp := *cu.data
		d.overviewCacheMu.RUnlock()
		return &cp, nil
	}
	d.overviewCacheMu.RUnlock()

	res, err, _ := d.overviewSF.Do(cacheKey, func() (any, error) {
		d.overviewCacheMu.RLock()
		if cu, ok := d.overviewCache[cacheKey]; ok && time.Now().Before(cu.expiry) {
			cp := *cu.data
			d.overviewCacheMu.RUnlock()
			return &cp, nil
		}
		d.overviewCacheMu.RUnlock()

		var ids []int64
		metaByID := make(map[int64]seriesMetaInfo)
		d.cacheMu.RLock()
		for id, meta := range d.seriesMeta {
			switch meta.Name {
			case MetricTrafficBytesRate, MetricWanTrafficBytesRate, MetricLanTrafficBytesRate:
				ids = append(ids, id)
				metaByID[id] = meta
			}
		}
		d.cacheMu.RUnlock()

		sums, err := d.sumSeriesRange(ids, fromUnix, toUnix)
		if err != nil {
			return nil, err
		}

		interval := d.sampleInterval()
		ov := &OverviewPeriodUsage{}

		for sID, sumRate := range sums {
			if sumRate <= 0 {
				continue
			}
			meta := metaByID[sID]
			b := uint64(sumRate * interval)
			switch meta.Name {
			case MetricTrafficBytesRate:
				if meta.Direction == "ingress" {
					ov.TotalDownloadBytes = b
				} else if meta.Direction == "egress" {
					ov.TotalUploadBytes = b
				}
			case MetricWanTrafficBytesRate:
				if meta.Direction == "ingress" {
					ov.WanDownloadBytes = b
				} else if meta.Direction == "egress" {
					ov.WanUploadBytes = b
				}
			case MetricLanTrafficBytesRate:
				if meta.Direction == "ingress" {
					ov.LanDownloadBytes = b
				} else if meta.Direction == "egress" {
					ov.LanUploadBytes = b
				}
			}
		}

		if ov.TotalDownloadBytes == 0 && (ov.WanDownloadBytes > 0 || ov.LanDownloadBytes > 0) {
			ov.TotalDownloadBytes = ov.WanDownloadBytes + ov.LanDownloadBytes
		}
		if ov.TotalUploadBytes == 0 && (ov.WanUploadBytes > 0 || ov.LanUploadBytes > 0) {
			ov.TotalUploadBytes = ov.WanUploadBytes + ov.LanUploadBytes
		}

		ttl := 15 * time.Second
		if !isLive {
			ttl = 5 * time.Minute
		}
		nowTime := time.Now()
		d.overviewCacheMu.Lock()
		evictExpiredOrOldest(d.overviewCache, maxUsageCache, func(c cachedOverviewUsage) bool {
			return !nowTime.Before(c.expiry)
		})
		d.overviewCache[cacheKey] = cachedOverviewUsage{expiry: nowTime.Add(ttl), data: ov}
		d.overviewCacheMu.Unlock()

		cp := *ov
		return &cp, nil
	})
	if err != nil {
		return nil, err
	}
	return res.(*OverviewPeriodUsage), nil
}
