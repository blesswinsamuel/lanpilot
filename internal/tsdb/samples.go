package tsdb

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

const (
	sqlInChunkSize = 500
	maxUsageCache  = 64
)

func (d *DB) InsertSamples(samples []Sample) error {
	if len(samples) == 0 {
		return nil
	}

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.db.Begin()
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

	stmt, err := tx.Prepare("INSERT OR REPLACE INTO samples(series_id, timestamp, value) VALUES(?, ?, ?)")
	if err != nil {
		return fmt.Errorf("prepare insert: %w", err)
	}
	defer stmt.Close()

	for _, s := range samples {
		seriesID, err := resolveSeriesID(s.Metric, s.Labels)
		if err != nil {
			return err
		}
		if _, err := stmt.Exec(seriesID, s.Timestamp.Unix(), s.Value); err != nil {
			return fmt.Errorf("exec insert: %w", err)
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

	for start := 0; start < len(allIDs); start += sqlInChunkSize {
		end := start + sqlInChunkSize
		if end > len(allIDs) {
			end = len(allIDs)
		}
		chunk := allIDs[start:end]
		placeholders := make([]string, len(chunk))
		args := make([]any, 0, 4+len(chunk))
		args = append(args, stepSeconds, stepSeconds)
		for i, id := range chunk {
			placeholders[i] = "?"
			args = append(args, id)
		}
		args = append(args, fromUnix, toUnix)

		q := fmt.Sprintf(`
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

		rows, err := d.db.Query(q, args...)
		if err != nil {
			return nil, fmt.Errorf("query samples: %w", err)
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

func cloneDeviceUsageMap(src map[string]*DevicePeriodUsage) map[string]*DevicePeriodUsage {
	out := make(map[string]*DevicePeriodUsage, len(src))
	for ip, u := range src {
		if u == nil {
			continue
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
		out[ip] = cp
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
		// Drop arbitrary oldest-batch entries rather than clearing everything (avoids stampede).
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

func (d *DB) GetDeviceUsageByPeriod(fromUnix, toUnix int64) (map[string]*DevicePeriodUsage, error) {
	now := time.Now().Unix()
	isLive := (now-toUnix) >= -10 && (now-toUnix) <= 60

	cacheKey := fmt.Sprintf("hist:%d:%d", fromUnix, toUnix)
	if isLive {
		cacheKey = fmt.Sprintf("live:%d", toUnix-fromUnix)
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

		usage, err := d.calculateDeviceUsage(fromUnix, toUnix)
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

func (d *DB) calculateDeviceUsage(fromUnix, toUnix int64) (map[string]*DevicePeriodUsage, error) {
	q := `
	SELECT s.id, SUM(sm.value)
	FROM series s
	JOIN samples sm ON sm.series_id = s.id
	WHERE s.name IN (?, ?, ?, ?, ?)
	  AND sm.timestamp >= ? AND sm.timestamp <= ?
	GROUP BY s.id
	`
	rows, err := d.db.Query(
		q,
		MetricDeviceTrafficBytesRate,
		MetricDeviceWanBytesRate,
		MetricDeviceLanBytesRate,
		MetricDeviceProtocolBytesRate,
		MetricDevicePeerBytesRate,
		fromUnix, toUnix,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	interval := d.sampleInterval()
	usage := make(map[string]*DevicePeriodUsage)

	for rows.Next() {
		var seriesID int64
		var sumRate sql.NullFloat64
		if err := rows.Scan(&seriesID, &sumRate); err != nil {
			return nil, fmt.Errorf("scan device usage: %w", err)
		}
		if !sumRate.Valid || sumRate.Float64 <= 0 {
			continue
		}

		d.cacheMu.RLock()
		meta, ok := d.seriesMeta[seriesID]
		d.cacheMu.RUnlock()
		if !ok || meta.IP == "" {
			continue
		}

		u, exists := usage[meta.IP]
		if !exists {
			u = &DevicePeriodUsage{}
			usage[meta.IP] = u
		}

		b := uint64(sumRate.Float64 * interval)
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
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate device usage: %w", err)
	}
	return usage, nil
}

func (d *DB) GetOverviewUsageByPeriod(fromUnix, toUnix int64) (*OverviewPeriodUsage, error) {
	now := time.Now().Unix()
	isLive := (now-toUnix) >= -10 && (now-toUnix) <= 60

	cacheKey := fmt.Sprintf("ov_hist:%d:%d", fromUnix, toUnix)
	if isLive {
		cacheKey = fmt.Sprintf("ov_live:%d", toUnix-fromUnix)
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

		q := `
		SELECT s.id, SUM(sm.value)
		FROM series s
		JOIN samples sm ON sm.series_id = s.id
		WHERE s.name IN (?, ?, ?)
		  AND sm.timestamp >= ? AND sm.timestamp <= ?
		GROUP BY s.id
		`
		rows, err := d.db.Query(
			q,
			MetricTrafficBytesRate,
			MetricWanTrafficBytesRate,
			MetricLanTrafficBytesRate,
			fromUnix, toUnix,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		interval := d.sampleInterval()
		ov := &OverviewPeriodUsage{}

		for rows.Next() {
			var sID int64
			var sumRate sql.NullFloat64
			if err := rows.Scan(&sID, &sumRate); err != nil {
				return nil, fmt.Errorf("scan overview usage: %w", err)
			}
			if !sumRate.Valid || sumRate.Float64 <= 0 {
				continue
			}
			d.cacheMu.RLock()
			meta, ok := d.seriesMeta[sID]
			d.cacheMu.RUnlock()
			if !ok {
				continue
			}
			b := uint64(sumRate.Float64 * interval)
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
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("iterate overview usage: %w", err)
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
