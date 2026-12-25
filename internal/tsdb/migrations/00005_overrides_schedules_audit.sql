-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS device_overrides (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    mac TEXT NOT NULL DEFAULT '',
    ip TEXT NOT NULL DEFAULT '',
    tag TEXT NOT NULL,
    action TEXT NOT NULL CHECK(action IN ('add', 'remove')),
    reason TEXT NOT NULL DEFAULT '',
    expires_at INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_device_overrides_expires ON device_overrides(expires_at);

CREATE TABLE IF NOT EXISTS tag_schedules (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    target_type TEXT NOT NULL CHECK(target_type IN ('device', 'tag')),
    target_value TEXT NOT NULL,
    tag TEXT NOT NULL,
    action TEXT NOT NULL CHECK(action IN ('add', 'remove')),
    days_of_week TEXT NOT NULL DEFAULT '0,1,2,3,4,5,6',
    start_time TEXT NOT NULL,
    end_time TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp_unix INTEGER NOT NULL,
    actor TEXT NOT NULL DEFAULT 'admin',
    action TEXT NOT NULL,
    target TEXT NOT NULL DEFAULT '',
    details TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_audit_log_timestamp ON audit_log(timestamp_unix DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS audit_log;
DROP TABLE IF EXISTS tag_schedules;
DROP TABLE IF EXISTS device_overrides;
-- +goose StatementEnd
