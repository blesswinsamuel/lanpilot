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

type cachedOverviewUsage struct {
	expiry time.Time
	data   *OverviewPeriodUsage
}

type DB struct {
	db                 *sql.DB
	isMemory           bool
	sampleIntervalBits atomic.Uint64

	seriesCache map[string]int64
	seriesMeta  map[int64]seriesMetaInfo
	cacheMu     sync.RWMutex
	writeMu     sync.Mutex

	usageCacheMu    sync.RWMutex
	usageCache      map[string]cachedUsage
	overviewCacheMu sync.RWMutex
	overviewCache   map[string]cachedOverviewUsage
	usageSF         singleflight.Group
	overviewSF      singleflight.Group

	workerWG sync.WaitGroup
}

func isMemoryDSN(raw string) bool {
	return raw == ":memory:" || strings.HasPrefix(raw, ":memory:?") || strings.Contains(raw, "mode=memory")
}

func buildSQLiteDSN(dbPath string) (string, bool) {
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

	addPragma("foreign_keys", "1")
	addPragma("busy_timeout", "5000")
	addPragma("cache_size", "-8000")
	addPragma("temp_store", "MEMORY")
	if !isMem {
		addPragma("journal_mode", "WAL")
		addPragma("synchronous", "NORMAL")
		addPragma("journal_size_limit", "67108864")
	}

	encoded := q.Encode()
	if encoded == "" {
		return base, isMem
	}
	return base + "?" + encoded, isMem
}

func Open(dbPath string) (*DB, error) {
	dsn, isMem := buildSQLiteDSN(dbPath)

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite db: %w", err)
	}

	// Private :memory: databases are per-connection in SQLite; keep strictly 1 connection.
	if isMem {
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	} else {
		db.SetMaxOpenConns(5)
		db.SetMaxIdleConns(5)
	}

	subFS, err := fs.Sub(migrationFS, "migrations")
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("sub migration fs: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, subFS)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("create goose provider: %w", err)
	}
	if _, err := provider.Up(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("run goose migrations: %w", err)
	}

	t := &DB{
		db:            db,
		isMemory:      isMem,
		seriesCache:   make(map[string]int64),
		seriesMeta:    make(map[int64]seriesMetaInfo),
		usageCache:    make(map[string]cachedUsage),
		overviewCache: make(map[string]cachedOverviewUsage),
	}
	t.SetSampleInterval(15 * time.Second)

	if err := t.loadSeriesCache(); err != nil {
		db.Close()
		return nil, fmt.Errorf("load series cache: %w", err)
	}

	return t, nil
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
	return d.db.Close()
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
	rows, err := d.db.Query("SELECT id, name, labels_json FROM series")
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
