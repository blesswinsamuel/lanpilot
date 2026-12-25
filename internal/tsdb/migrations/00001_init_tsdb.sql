-- +goose Up
CREATE TABLE series (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    labels_json TEXT NOT NULL,
    UNIQUE(name, labels_json)
);

CREATE INDEX idx_series_name ON series(name);

CREATE TABLE samples (
    series_id INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE,
    timestamp INTEGER NOT NULL,
    value REAL NOT NULL,
    PRIMARY KEY (series_id, timestamp)
) WITHOUT ROWID;

CREATE INDEX idx_samples_timestamp ON samples(timestamp);

CREATE TABLE devices (
    mac TEXT PRIMARY KEY,
    ip TEXT NOT NULL DEFAULT '',
    hostname TEXT NOT NULL DEFAULT '',
    interface TEXT NOT NULL DEFAULT '',
    first_seen INTEGER NOT NULL,
    last_seen INTEGER NOT NULL
);

CREATE INDEX idx_devices_last_seen ON devices(last_seen DESC);

CREATE TABLE internet_outages (
    id INTEGER PRIMARY KEY,
    start_time INTEGER NOT NULL,
    end_time INTEGER NOT NULL DEFAULT 0,
    duration_seconds REAL NOT NULL DEFAULT 0,
    status TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_internet_outages_start_time ON internet_outages(start_time DESC);

CREATE TABLE ddns_history (
    id INTEGER PRIMARY KEY,
    timestamp_unix INTEGER NOT NULL,
    provider TEXT NOT NULL,
    ipv4 TEXT NOT NULL DEFAULT '',
    ipv6 TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL,
    message TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_ddns_history_ts ON ddns_history(timestamp_unix DESC);

CREATE TABLE device_overrides (
    id INTEGER PRIMARY KEY,
    mac TEXT NOT NULL DEFAULT '',
    ip TEXT NOT NULL DEFAULT '',
    tag TEXT NOT NULL,
    action TEXT NOT NULL CHECK(action IN ('add', 'remove')),
    reason TEXT NOT NULL DEFAULT '',
    expires_at INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    CHECK(mac != '' OR ip != '')
);

CREATE INDEX idx_device_overrides_expires ON device_overrides(expires_at);
CREATE INDEX idx_device_overrides_mac_tag ON device_overrides(mac, tag);
CREATE INDEX idx_device_overrides_ip_tag ON device_overrides(ip, tag);

CREATE TABLE tag_schedules (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    target_type TEXT NOT NULL CHECK(target_type IN ('device', 'tag')),
    target_value TEXT NOT NULL,
    tag TEXT NOT NULL,
    action TEXT NOT NULL CHECK(action IN ('add', 'remove')),
    days_of_week TEXT NOT NULL,
    start_time TEXT NOT NULL,
    end_time TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL
);

CREATE TABLE audit_log (
    id INTEGER PRIMARY KEY,
    timestamp_unix INTEGER NOT NULL,
    actor TEXT NOT NULL,
    action TEXT NOT NULL,
    target TEXT NOT NULL DEFAULT '',
    details TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_audit_log_ts ON audit_log(timestamp_unix DESC, id DESC);

-- +goose Down
DROP TABLE IF EXISTS audit_log;
DROP TABLE IF EXISTS tag_schedules;
DROP TABLE IF EXISTS device_overrides;
DROP TABLE IF EXISTS ddns_history;
DROP TABLE IF EXISTS internet_outages;
DROP TABLE IF EXISTS devices;
DROP TABLE IF EXISTS samples;
DROP TABLE IF EXISTS series;
