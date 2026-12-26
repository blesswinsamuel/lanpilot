package store

import (
	"database/sql"
	"fmt"
	"time"
)

const (
	bucket1m = int64(60)
	bucket5m = int64(300)
	bucket1h = int64(3600)
)

// TrafficCounters holds exact byte and packet deltas for a sampling interval.
type TrafficCounters struct {
	WanRxBytes   uint64
	WanTxBytes   uint64
	LanRxBytes   uint64
	LanTxBytes   uint64
	WanRxPackets uint64
	WanTxPackets uint64
	LanRxPackets uint64
	LanTxPackets uint64
}

// DeviceTrafficDelta holds exact byte deltas for a single device IP.
type DeviceTrafficDelta struct {
	IP         string
	WanRxBytes uint64
	WanTxBytes uint64
	LanRxBytes uint64
	LanTxBytes uint64
}

// DeviceProtoDelta holds exact byte deltas for a device IP and L4 protocol.
type DeviceProtoDelta struct {
	IP       string
	Protocol string
	RxBytes  uint64
	TxBytes  uint64
}

// TrafficBatch represents one exact-delta tick emitted by the sampler.
type TrafficBatch struct {
	Timestamp     time.Time
	ActiveDevices int
	Router        TrafficCounters
	Devices       []DeviceTrafficDelta
	Protocols     []DeviceProtoDelta
}

// RouterTrafficPoint is one downsampled bucket for router-level charts.
type RouterTrafficPoint struct {
	TimestampUnix int64
	BucketSeconds int64
	WanRxBytes    uint64
	WanTxBytes    uint64
	LanRxBytes    uint64
	LanTxBytes    uint64
	WanRxPackets  uint64
	WanTxPackets  uint64
	LanRxPackets  uint64
	LanTxPackets  uint64
	ActiveDevices int
}

// DeviceTrafficPoint is one downsampled bucket for a single device chart.
type DeviceTrafficPoint struct {
	TimestampUnix int64
	BucketSeconds int64
	WanRxBytes    uint64
	WanTxBytes    uint64
	LanRxBytes    uint64
	LanTxBytes    uint64
}

// DevicePeriodUsage aggregates exact byte totals for one device IP over a time window.
type DevicePeriodUsage struct {
	WanRxBytes uint64
	WanTxBytes uint64
	LanRxBytes uint64
	LanTxBytes uint64
	Protocols  map[string]ProtoUsage
}

// ProtoUsage holds byte totals for a single protocol.
type ProtoUsage struct {
	RxBytes uint64
	TxBytes uint64
}

// OverviewPeriodUsage aggregates exact byte totals across the whole router.
type OverviewPeriodUsage struct {
	WanRxBytes uint64
	WanTxBytes uint64
	LanRxBytes uint64
	LanTxBytes uint64
}

// TopTalker ranks a device IP by exact WAN+LAN bytes transferred in a window.
type TopTalker struct {
	IP         string
	WanRxBytes uint64
	WanTxBytes uint64
	LanRxBytes uint64
	LanTxBytes uint64
}

// RecordTraffic atomically inserts exact deltas into 1m, 5m, and 1h rollup tables.
func (s *Store) RecordTraffic(batch TrafficBatch) error {
	ts := batch.Timestamp.Unix()
	if ts <= 0 {
		ts = time.Now().Unix()
	}
	b1m := (ts / bucket1m) * bucket1m
	b5m := (ts / bucket5m) * bucket5m
	b1h := (ts / bucket1h) * bucket1h

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	tx, err := s.writeDB.Begin()
	if err != nil {
		return fmt.Errorf("begin traffic tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	r := batch.Router
	if _, err := tx.Exec(`
		INSERT INTO traffic_router_1m(bucket, wan_rx_bytes, wan_tx_bytes, lan_rx_bytes, lan_tx_bytes, wan_rx_packets, wan_tx_packets, lan_rx_packets, lan_tx_packets, active_devices)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(bucket) DO UPDATE SET
			wan_rx_bytes = wan_rx_bytes + excluded.wan_rx_bytes,
			wan_tx_bytes = wan_tx_bytes + excluded.wan_tx_bytes,
			lan_rx_bytes = lan_rx_bytes + excluded.lan_rx_bytes,
			lan_tx_bytes = lan_tx_bytes + excluded.lan_tx_bytes,
			wan_rx_packets = wan_rx_packets + excluded.wan_rx_packets,
			wan_tx_packets = wan_tx_packets + excluded.wan_tx_packets,
			lan_rx_packets = lan_rx_packets + excluded.lan_rx_packets,
			lan_tx_packets = lan_tx_packets + excluded.lan_tx_packets,
			active_devices = MAX(active_devices, excluded.active_devices)
	`, b1m, int64(r.WanRxBytes), int64(r.WanTxBytes), int64(r.LanRxBytes), int64(r.LanTxBytes),
		int64(r.WanRxPackets), int64(r.WanTxPackets), int64(r.LanRxPackets), int64(r.LanTxPackets), batch.ActiveDevices); err != nil {
		return fmt.Errorf("upsert traffic_router_1m: %w", err)
	}

	for _, tbl := range []struct {
		name   string
		bucket int64
	}{
		{"traffic_router_5m", b5m},
		{"traffic_router_1h", b1h},
	} {
		q := fmt.Sprintf(`
			INSERT INTO %s(bucket, wan_rx_bytes, wan_tx_bytes, lan_rx_bytes, lan_tx_bytes, wan_rx_packets, wan_tx_packets, lan_rx_packets, lan_tx_packets, active_devices_max)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(bucket) DO UPDATE SET
				wan_rx_bytes = wan_rx_bytes + excluded.wan_rx_bytes,
				wan_tx_bytes = wan_tx_bytes + excluded.wan_tx_bytes,
				lan_rx_bytes = lan_rx_bytes + excluded.lan_rx_bytes,
				lan_tx_bytes = lan_tx_bytes + excluded.lan_tx_bytes,
				wan_rx_packets = wan_rx_packets + excluded.wan_rx_packets,
				wan_tx_packets = wan_tx_packets + excluded.wan_tx_packets,
				lan_rx_packets = lan_rx_packets + excluded.lan_rx_packets,
				lan_tx_packets = lan_tx_packets + excluded.lan_tx_packets,
				active_devices_max = MAX(active_devices_max, excluded.active_devices_max)
		`, tbl.name)
		if _, err := tx.Exec(q, tbl.bucket, int64(r.WanRxBytes), int64(r.WanTxBytes), int64(r.LanRxBytes), int64(r.LanTxBytes),
			int64(r.WanRxPackets), int64(r.WanTxPackets), int64(r.LanRxPackets), int64(r.LanTxPackets), batch.ActiveDevices); err != nil {
			return fmt.Errorf("upsert %s: %w", tbl.name, err)
		}
	}

	if len(batch.Devices) > 0 {
		for _, tbl := range []struct {
			name   string
			bucket int64
		}{
			{"traffic_device_1m", b1m},
			{"traffic_device_5m", b5m},
			{"traffic_device_1h", b1h},
		} {
			q := fmt.Sprintf(`
				INSERT INTO %s(ip, bucket, wan_rx_bytes, wan_tx_bytes, lan_rx_bytes, lan_tx_bytes)
				VALUES(?, ?, ?, ?, ?, ?)
				ON CONFLICT(ip, bucket) DO UPDATE SET
					wan_rx_bytes = wan_rx_bytes + excluded.wan_rx_bytes,
					wan_tx_bytes = wan_tx_bytes + excluded.wan_tx_bytes,
					lan_rx_bytes = lan_rx_bytes + excluded.lan_rx_bytes,
					lan_tx_bytes = lan_tx_bytes + excluded.lan_tx_bytes
			`, tbl.name)
			stmt, err := tx.Prepare(q)
			if err != nil {
				return fmt.Errorf("prepare %s: %w", tbl.name, err)
			}
			for _, d := range batch.Devices {
				if d.IP == "" || (d.WanRxBytes == 0 && d.WanTxBytes == 0 && d.LanRxBytes == 0 && d.LanTxBytes == 0) {
					continue
				}
				if _, err := stmt.Exec(d.IP, tbl.bucket, int64(d.WanRxBytes), int64(d.WanTxBytes), int64(d.LanRxBytes), int64(d.LanTxBytes)); err != nil {
					_ = stmt.Close()
					return fmt.Errorf("exec %s: %w", tbl.name, err)
				}
			}
			_ = stmt.Close()
		}
	}

	if len(batch.Protocols) > 0 {
		stmt, err := tx.Prepare(`
			INSERT INTO traffic_device_proto_5m(ip, protocol, bucket, rx_bytes, tx_bytes)
			VALUES(?, ?, ?, ?, ?)
			ON CONFLICT(ip, protocol, bucket) DO UPDATE SET
				rx_bytes = rx_bytes + excluded.rx_bytes,
				tx_bytes = tx_bytes + excluded.tx_bytes
		`)
		if err != nil {
			return fmt.Errorf("prepare traffic_device_proto_5m: %w", err)
		}
		for _, p := range batch.Protocols {
			if p.IP == "" || p.Protocol == "" || (p.RxBytes == 0 && p.TxBytes == 0) {
				continue
			}
			if _, err := stmt.Exec(p.IP, p.Protocol, b5m, int64(p.RxBytes), int64(p.TxBytes)); err != nil {
				_ = stmt.Close()
				return fmt.Errorf("exec traffic_device_proto_5m: %w", err)
			}
		}
		_ = stmt.Close()
	}

	return tx.Commit()
}

func chooseTrafficTier(fromUnix, toUnix int64, stepSeconds int) (table string, width int64, activeCol string) {
	span := toUnix - fromUnix
	if stepSeconds <= 0 {
		switch {
		case span <= 2*3600:
			stepSeconds = int(bucket1m)
		case span <= 48*3600:
			stepSeconds = int(bucket5m)
		default:
			stepSeconds = int(bucket1h)
		}
	}
	nowUnix := time.Now().Unix()
	switch {
	case stepSeconds >= int(bucket1h) || span > 48*3600 || fromUnix < nowUnix-7*24*3600:
		return "traffic_router_1h", bucket1h, "active_devices_max"
	case stepSeconds >= int(bucket5m) || fromUnix < nowUnix-23*3600:
		return "traffic_router_5m", bucket5m, "active_devices_max"
	default:
		return "traffic_router_1m", bucket1m, "active_devices"
	}
}

func chooseDeviceTier(fromUnix, toUnix int64, stepSeconds int) (table string, width int64) {
	span := toUnix - fromUnix
	if stepSeconds <= 0 {
		switch {
		case span <= 2*3600:
			stepSeconds = int(bucket1m)
		case span <= 48*3600:
			stepSeconds = int(bucket5m)
		default:
			stepSeconds = int(bucket1h)
		}
	}
	nowUnix := time.Now().Unix()
	switch {
	case stepSeconds >= int(bucket1h) || span > 48*3600 || fromUnix < nowUnix-7*24*3600:
		return "traffic_device_1h", bucket1h
	case stepSeconds >= int(bucket5m) || fromUnix < nowUnix-23*3600:
		return "traffic_device_5m", bucket5m
	default:
		return "traffic_device_1m", bucket1m
	}
}

// QueryRouterTraffic returns bucketed router traffic with exact byte/packet deltas per bucket.
func (s *Store) QueryRouterTraffic(fromUnix, toUnix int64, stepSeconds int) ([]RouterTrafficPoint, error) {
	table, width, activeCol := chooseTrafficTier(fromUnix, toUnix, stepSeconds)
	outStep := width
	if stepSeconds > int(width) {
		outStep = (int64(stepSeconds) / width) * width
	}
	bFrom := (fromUnix / width) * width

	q := fmt.Sprintf(`
		SELECT (bucket / ?) * ? AS out_b,
		       SUM(wan_rx_bytes), SUM(wan_tx_bytes),
		       SUM(lan_rx_bytes), SUM(lan_tx_bytes),
		       SUM(wan_rx_packets), SUM(wan_tx_packets),
		       SUM(lan_rx_packets), SUM(lan_tx_packets),
		       MAX(%s)
		FROM %s
		WHERE bucket >= ? AND bucket <= ?
		GROUP BY out_b
		ORDER BY out_b ASC
	`, activeCol, table)

	rows, err := s.readDB.Query(q, outStep, outStep, bFrom, toUnix)
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", table, err)
	}
	defer rows.Close()

	var out []RouterTrafficPoint
	for rows.Next() {
		var p RouterTrafficPoint
		p.BucketSeconds = outStep
		if err := rows.Scan(
			&p.TimestampUnix,
			&p.WanRxBytes, &p.WanTxBytes,
			&p.LanRxBytes, &p.LanTxBytes,
			&p.WanRxPackets, &p.WanTxPackets,
			&p.LanRxPackets, &p.LanTxPackets,
			&p.ActiveDevices,
		); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// QueryDeviceTraffic returns bucketed traffic for one device IP.
func (s *Store) QueryDeviceTraffic(ip string, fromUnix, toUnix int64, stepSeconds int) ([]DeviceTrafficPoint, error) {
	if ip == "" {
		return nil, nil
	}
	table, width := chooseDeviceTier(fromUnix, toUnix, stepSeconds)
	outStep := width
	if stepSeconds > int(width) {
		outStep = (int64(stepSeconds) / width) * width
	}
	bFrom := (fromUnix / width) * width

	q := fmt.Sprintf(`
		SELECT (bucket / ?) * ? AS out_b,
		       SUM(wan_rx_bytes), SUM(wan_tx_bytes),
		       SUM(lan_rx_bytes), SUM(lan_tx_bytes)
		FROM %s
		WHERE ip = ? AND bucket >= ? AND bucket <= ?
		GROUP BY out_b
		ORDER BY out_b ASC
	`, table)

	rows, err := s.readDB.Query(q, outStep, outStep, ip, bFrom, toUnix)
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", table, err)
	}
	defer rows.Close()

	var out []DeviceTrafficPoint
	for rows.Next() {
		var p DeviceTrafficPoint
		p.BucketSeconds = outStep
		if err := rows.Scan(&p.TimestampUnix, &p.WanRxBytes, &p.WanTxBytes, &p.LanRxBytes, &p.LanTxBytes); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetOverviewUsage returns exact router byte totals across [fromUnix, toUnix].
func (s *Store) GetOverviewUsage(fromUnix, toUnix int64) (OverviewPeriodUsage, error) {
	table, width, _ := chooseTrafficTier(fromUnix, toUnix, 0)
	bFrom := (fromUnix / width) * width
	var u OverviewPeriodUsage
	var wRx, wTx, lRx, lTx sql.NullInt64
	q := fmt.Sprintf(`
		SELECT SUM(wan_rx_bytes), SUM(wan_tx_bytes), SUM(lan_rx_bytes), SUM(lan_tx_bytes)
		FROM %s WHERE bucket >= ? AND bucket <= ?
	`, table)
	if err := s.readDB.QueryRow(q, bFrom, toUnix).Scan(&wRx, &wTx, &lRx, &lTx); err != nil {
		return u, fmt.Errorf("overview usage from %s: %w", table, err)
	}
	if wRx.Valid && wRx.Int64 > 0 {
		u.WanRxBytes = uint64(wRx.Int64)
	}
	if wTx.Valid && wTx.Int64 > 0 {
		u.WanTxBytes = uint64(wTx.Int64)
	}
	if lRx.Valid && lRx.Int64 > 0 {
		u.LanRxBytes = uint64(lRx.Int64)
	}
	if lTx.Valid && lTx.Int64 > 0 {
		u.LanTxBytes = uint64(lTx.Int64)
	}
	return u, nil
}

// GetDeviceSummaryUsage returns exact byte totals per device IP across [fromUnix, toUnix].
func (s *Store) GetDeviceSummaryUsage(fromUnix, toUnix int64) (map[string]DevicePeriodUsage, error) {
	table, width := chooseDeviceTier(fromUnix, toUnix, 0)
	bFrom := (fromUnix / width) * width
	q := fmt.Sprintf(`
		SELECT ip, SUM(wan_rx_bytes), SUM(wan_tx_bytes), SUM(lan_rx_bytes), SUM(lan_tx_bytes)
		FROM %s WHERE bucket >= ? AND bucket <= ?
		GROUP BY ip
	`, table)
	rows, err := s.readDB.Query(q, bFrom, toUnix)
	if err != nil {
		return nil, fmt.Errorf("device summary usage from %s: %w", table, err)
	}
	defer rows.Close()

	out := make(map[string]DevicePeriodUsage)
	for rows.Next() {
		var ip string
		var u DevicePeriodUsage
		if err := rows.Scan(&ip, &u.WanRxBytes, &u.WanTxBytes, &u.LanRxBytes, &u.LanTxBytes); err != nil {
			return nil, err
		}
		out[ip] = u
	}
	return out, rows.Err()
}

// GetDeviceDetailUsage returns exact byte totals including per-protocol breakdown for one IP.
func (s *Store) GetDeviceDetailUsage(ip string, fromUnix, toUnix int64) (DevicePeriodUsage, error) {
	var u DevicePeriodUsage
	if ip == "" {
		return u, nil
	}
	table, width := chooseDeviceTier(fromUnix, toUnix, 0)
	bFrom := (fromUnix / width) * width
	var wRx, wTx, lRx, lTx sql.NullInt64
	q := fmt.Sprintf(`
		SELECT SUM(wan_rx_bytes), SUM(wan_tx_bytes), SUM(lan_rx_bytes), SUM(lan_tx_bytes)
		FROM %s WHERE ip = ? AND bucket >= ? AND bucket <= ?
	`, table)
	if err := s.readDB.QueryRow(q, ip, bFrom, toUnix).Scan(&wRx, &wTx, &lRx, &lTx); err != nil {
		return u, fmt.Errorf("device detail usage from %s: %w", table, err)
	}
	if wRx.Valid && wRx.Int64 > 0 {
		u.WanRxBytes = uint64(wRx.Int64)
	}
	if wTx.Valid && wTx.Int64 > 0 {
		u.WanTxBytes = uint64(wTx.Int64)
	}
	if lRx.Valid && lRx.Int64 > 0 {
		u.LanRxBytes = uint64(lRx.Int64)
	}
	if lTx.Valid && lTx.Int64 > 0 {
		u.LanTxBytes = uint64(lTx.Int64)
	}

	protoFrom := (fromUnix / bucket5m) * bucket5m
	rows, err := s.readDB.Query(`
		SELECT protocol, SUM(rx_bytes), SUM(tx_bytes)
		FROM traffic_device_proto_5m
		WHERE ip = ? AND bucket >= ? AND bucket <= ?
		GROUP BY protocol
	`, ip, protoFrom, toUnix)
	if err != nil {
		return u, fmt.Errorf("device proto usage: %w", err)
	}
	defer rows.Close()

	protos := make(map[string]ProtoUsage)
	for rows.Next() {
		var name string
		var pu ProtoUsage
		if err := rows.Scan(&name, &pu.RxBytes, &pu.TxBytes); err != nil {
			return u, err
		}
		protos[name] = pu
	}
	if len(protos) > 0 {
		u.Protocols = protos
	}
	return u, rows.Err()
}

// GetTopTalkers returns the highest-volume devices over [fromUnix, toUnix].
func (s *Store) GetTopTalkers(fromUnix, toUnix int64, limit int, wanOnly bool) ([]TopTalker, error) {
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	table, width := chooseDeviceTier(fromUnix, toUnix, 0)
	bFrom := (fromUnix / width) * width
	orderExpr := "SUM(wan_rx_bytes + wan_tx_bytes + lan_rx_bytes + lan_tx_bytes)"
	if wanOnly {
		orderExpr = "SUM(wan_rx_bytes + wan_tx_bytes)"
	}
	q := fmt.Sprintf(`
		SELECT ip, SUM(wan_rx_bytes), SUM(wan_tx_bytes), SUM(lan_rx_bytes), SUM(lan_tx_bytes)
		FROM %s
		WHERE bucket >= ? AND bucket <= ?
		GROUP BY ip
		ORDER BY %s DESC
		LIMIT ?
	`, table, orderExpr)
	rows, err := s.readDB.Query(q, bFrom, toUnix, limit)
	if err != nil {
		return nil, fmt.Errorf("top talkers from %s: %w", table, err)
	}
	defer rows.Close()

	var out []TopTalker
	for rows.Next() {
		var t TopTalker
		if err := rows.Scan(&t.IP, &t.WanRxBytes, &t.WanTxBytes, &t.LanRxBytes, &t.LanTxBytes); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
