package tsdb

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pressly/goose/v3"
	"golang.org/x/sync/singleflight"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

type Sample struct {
	Metric    string
	Labels    map[string]string
	Timestamp time.Time
	Value     float64
}

type TimeSeriesPoint struct {
	TimestampUnix int64
	Value         float64
	MinValue      float64
	MaxValue      float64
}

type TimeSeriesResult struct {
	MetricName string
	Labels     map[string]string
	Points     []TimeSeriesPoint
}

type TimeSeriesQuerySpec struct {
	MetricName  string
	MatchLabels map[string]string
}

type PersistedDevice struct {
	HWAddr    string    `json:"hw_addr"`
	IPAddr    string    `json:"ip_addr"`
	Hostname  string    `json:"hostname"`
	Device    string    `json:"device"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

type seriesMetaInfo struct {
	Name      string
	Labels    map[string]string
	IP        string
	Direction string
	Protocol  string
	PeerIP    string
}

type cachedUsage struct {
	expiry time.Time
	data   map[string]*DevicePeriodUsage
}

type cachedDetailUsage struct {
	expiry time.Time
	data   *DevicePeriodUsage
}

type cachedOverviewUsage struct {
	expiry time.Time
	data   *OverviewPeriodUsage
}

type DB struct {
	writeDB            *sql.DB
	readDB             *sql.DB
	isMemory           bool
	sampleIntervalBits atomic.Uint64
	usageGen           atomic.Uint64

	seriesCache  map[string]int64
	seriesMeta   map[int64]seriesMetaInfo
	cacheMu      sync.RWMutex
	writeMu      sync.Mutex
	lastSampleTS map[int64]int64 // guarded by writeMu

	usageCacheMu    sync.RWMutex
	usageCache      map[string]cachedUsage
	detailCacheMu   sync.RWMutex
	detailCache     map[string]cachedDetailUsage
	overviewCacheMu sync.RWMutex
	overviewCache   map[string]cachedOverviewUsage
	usageSF         singleflight.Group
	detailSF        singleflight.Group
	overviewSF      singleflight.Group

	devicesCacheMu sync.RWMutex
	devicesCache   []PersistedDevice
	devicesLoaded  bool

	policyCacheMu      sync.RWMutex
	overridesCache     []DeviceOverride
	overridesLoaded    bool
	nextOverrideExpiry int64
	schedulesCache     []TagSchedule
	schedulesLoaded    bool

	workerWG sync.WaitGroup
}

func isMemoryDSN(raw string) bool {
	return raw == ":memory:" || strings.HasPrefix(raw, ":memory:?") || strings.Contains(raw, "mode=memory")
}

func buildSQLiteDSN(dbPath string, readOnly bool) (string, bool) {
	isMem := isMemoryDSN(dbPath)
	base := dbPath
	q := url.Values{}
	if idx := strings.Index(dbPath, "?"); idx >= 0 {
		base = dbPath[:idx]
		if parsed, err := url.ParseQuery(dbPath[idx+1:]); err == nil {
			q = parsed
		}
	}

	existingPragmas := make(map[string]bool)
	for _, p := range q["_pragma"] {
		if name, _, ok := strings.Cut(p, "("); ok {
			existingPragmas[strings.ToLower(strings.TrimSpace(name))] = true
		} else if name, _, ok := strings.Cut(p, "="); ok {
			existingPragmas[strings.ToLower(strings.TrimSpace(name))] = true
		}
	}

	addPragma := func(name, val string) {
		if !existingPragmas[strings.ToLower(name)] {
			q.Add("_pragma", fmt.Sprintf("%s(%s)", name, val))
		}
	}

	addPragma("busy_timeout", "5000")
	addPragma("temp_store", "MEMORY")

	if readOnly {
		q.Set("mode", "ro")
		addPragma("query_only", "1")
		addPragma("cache_size", "-8000")
	} else {
		addPragma("foreign_keys", "1")
		if !isMem {
			addPragma("cache_size", "-16000")
			addPragma("journal_mode", "WAL")
			addPragma("synchronous", "NORMAL")
			addPragma("journal_size_limit", "67108864")
		} else {
			addPragma("cache_size", "-8000")
		}
	}

	encoded := q.Encode()
	if encoded == "" {
		return base, isMem
	}
	return base + "?" + encoded, isMem
}

func Open(dbPath string) (*DB, error) {
	writeDSN, isMem := buildSQLiteDSN(dbPath, false)

	writeDB, err := sql.Open("sqlite", writeDSN)
	if err != nil {
		return nil, fmt.Errorf("open sqlite write db: %w", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)

	subFS, err := fs.Sub(migrationFS, "migrations")
	if err != nil {
		writeDB.Close()
		return nil, fmt.Errorf("sub migration fs: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, writeDB, subFS)
	if err != nil {
		writeDB.Close()
		return nil, fmt.Errorf("create goose provider: %w", err)
	}
	if _, err := provider.Up(context.Background()); err != nil {
		writeDB.Close()
		return nil, fmt.Errorf("run goose migrations: %w", err)
	}

	readDB := writeDB
	if !isMem {
		readDSN, _ := buildSQLiteDSN(dbPath, true)
		rdb, err := sql.Open("sqlite", readDSN)
		if err != nil {
			writeDB.Close()
			return nil, fmt.Errorf("open sqlite read db: %w", err)
		}
		rdb.SetMaxOpenConns(4)
		rdb.SetMaxIdleConns(4)
		readDB = rdb
	}

	t := &DB{
		writeDB:       writeDB,
		readDB:        readDB,
		isMemory:      isMem,
		seriesCache:   make(map[string]int64),
		seriesMeta:    make(map[int64]seriesMetaInfo),
		lastSampleTS:  make(map[int64]int64),
		usageCache:    make(map[string]cachedUsage),
		detailCache:   make(map[string]cachedDetailUsage),
		overviewCache: make(map[string]cachedOverviewUsage),
	}
	t.SetSampleInterval(15 * time.Second)

	if err := t.loadSeriesCache(); err != nil {
		_ = t.Close()
		return nil, fmt.Errorf("load series cache: %w", err)
	}
	if err := t.loadLastSampleTS(); err != nil {
		_ = t.Close()
		return nil, fmt.Errorf("load last sample timestamps: %w", err)
	}

	return t, nil
}

func (d *DB) loadLastSampleTS() error {
	rows, err := d.readDB.Query("SELECT series_id, MAX(timestamp) FROM samples GROUP BY series_id")
	if err != nil {
		return err
	}
	defer rows.Close()

	tsMap := make(map[int64]int64)
	for rows.Next() {
		var sID, maxTS int64
		if err := rows.Scan(&sID, &maxTS); err != nil {
			return fmt.Errorf("scan max sample ts: %w", err)
		}
		tsMap[sID] = maxTS
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate max sample ts: %w", err)
	}

	d.writeMu.Lock()
	d.lastSampleTS = tsMap
	d.writeMu.Unlock()
	return nil
}

func (d *DB) SetSampleInterval(interval time.Duration) {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	d.sampleIntervalBits.Store(math.Float64bits(interval.Seconds()))
}

func (d *DB) sampleInterval() float64 {
	v := math.Float64frombits(d.sampleIntervalBits.Load())
	if v <= 0 {
		return 15.0
	}
	return v
}

// Wait blocks until background workers started on this DB have exited.
func (d *DB) Wait() {
	d.workerWG.Wait()
}

func (d *DB) Close() error {
	d.workerWG.Wait()
	var readErr error
	if d.readDB != nil && d.readDB != d.writeDB {
		readErr = d.readDB.Close()
	}
	var writeErr error
	if d.writeDB != nil {
		writeErr = d.writeDB.Close()
	}
	if readErr != nil {
		return readErr
	}
	return writeErr
}

func canonicalLabels(labels map[string]string) string {
	if len(labels) == 0 {
		return "{}"
	}
	b, err := json.Marshal(labels)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func cloneLabels(in map[string]string) map[string]string {
	if len(in) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func parseSeriesMeta(name, labelsJSON string) (seriesMetaInfo, error) {
	var labels map[string]string
	if err := json.Unmarshal([]byte(labelsJSON), &labels); err != nil {
		return seriesMetaInfo{}, fmt.Errorf("unmarshal labels for series %q: %w", name, err)
	}
	if labels == nil {
		labels = map[string]string{}
	}
	return seriesMetaInfo{
		Name:      name,
		Labels:    labels,
		IP:        labels["ip"],
		Direction: labels["direction"],
		Protocol:  labels["protocol"],
		PeerIP:    labels["peer_ip"],
	}, nil
}

func (d *DB) loadSeriesCache() error {
	rows, err := d.readDB.Query("SELECT id, name, labels_json FROM series")
	if err != nil {
		return err
	}
	defer rows.Close()

	newCache := make(map[string]int64)
	newMeta := make(map[int64]seriesMetaInfo)
	for rows.Next() {
		var id int64
		var name, labelsJSON string
		if err := rows.Scan(&id, &name, &labelsJSON); err != nil {
			return fmt.Errorf("scan series: %w", err)
		}
		meta, err := parseSeriesMeta(name, labelsJSON)
		if err != nil {
			return err
		}
		newCache[name+":"+labelsJSON] = id
		newMeta[id] = meta
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate series: %w", err)
	}

	d.cacheMu.Lock()
	d.seriesCache = newCache
	d.seriesMeta = newMeta
	d.cacheMu.Unlock()
	return nil
}
