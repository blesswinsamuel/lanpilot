package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"net/url"
	"strings"
	"sync"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Store wraps an embedded SQLite database with a single writer pool and concurrent readers.
type Store struct {
	writeDB  *sql.DB
	readDB   *sql.DB
	isMemory bool

	writeMu sync.Mutex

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

// Open initializes the SQLite database and runs embedded goose migrations.
func Open(dbPath string) (*Store, error) {
	writeDSN, isMem := buildSQLiteDSN(dbPath, false)
	writeDB, err := sql.Open("sqlite", writeDSN)
	if err != nil {
		return nil, fmt.Errorf("open sqlite write db: %w", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)

	subFS, err := fs.Sub(migrationFS, "migrations")
	if err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("sub migration fs: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, writeDB, subFS)
	if err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("create goose provider: %w", err)
	}
	if _, err := provider.Up(context.Background()); err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("run goose migrations: %w", err)
	}

	readDB := writeDB
	if !isMem {
		readDSN, _ := buildSQLiteDSN(dbPath, true)
		rdb, err := sql.Open("sqlite", readDSN)
		if err != nil {
			_ = writeDB.Close()
			return nil, fmt.Errorf("open sqlite read db: %w", err)
		}
		rdb.SetMaxOpenConns(4)
		rdb.SetMaxIdleConns(4)
		readDB = rdb
	}

	return &Store{
		writeDB:  writeDB,
		readDB:   readDB,
		isMemory: isMem,
	}, nil
}

// Wait blocks until background workers started on this Store have exited.
func (s *Store) Wait() {
	s.workerWG.Wait()
}

// Close waits for background workers and closes database pools.
func (s *Store) Close() error {
	s.workerWG.Wait()
	var readErr, writeErr error
	if s.readDB != nil && s.readDB != s.writeDB {
		readErr = s.readDB.Close()
	}
	if s.writeDB != nil {
		writeErr = s.writeDB.Close()
	}
	if readErr != nil {
		return readErr
	}
	return writeErr
}
