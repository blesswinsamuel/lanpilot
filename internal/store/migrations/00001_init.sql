-- +goose Up
CREATE TABLE traffic_router_1m (
    bucket INTEGER PRIMARY KEY,
    wan_rx_bytes INTEGER NOT NULL DEFAULT 0,
    wan_tx_bytes INTEGER NOT NULL DEFAULT 0,
    lan_rx_bytes INTEGER NOT NULL DEFAULT 0,
    lan_tx_bytes INTEGER NOT NULL DEFAULT 0,
    wan_rx_packets INTEGER NOT NULL DEFAULT 0,
    wan_tx_packets INTEGER NOT NULL DEFAULT 0,
    lan_rx_packets INTEGER NOT NULL DEFAULT 0,
    lan_tx_packets INTEGER NOT NULL DEFAULT 0,
    active_devices INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;

CREATE TABLE traffic_router_5m (
    bucket INTEGER PRIMARY KEY,
    wan_rx_bytes INTEGER NOT NULL DEFAULT 0,
    wan_tx_bytes INTEGER NOT NULL DEFAULT 0,
    lan_rx_bytes INTEGER NOT NULL DEFAULT 0,
    lan_tx_bytes INTEGER NOT NULL DEFAULT 0,
    wan_rx_packets INTEGER NOT NULL DEFAULT 0,
    wan_tx_packets INTEGER NOT NULL DEFAULT 0,
    lan_rx_packets INTEGER NOT NULL DEFAULT 0,
    lan_tx_packets INTEGER NOT NULL DEFAULT 0,
    active_devices_max INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;

CREATE TABLE traffic_router_1h (
    bucket INTEGER PRIMARY KEY,
    wan_rx_bytes INTEGER NOT NULL DEFAULT 0,
    wan_tx_bytes INTEGER NOT NULL DEFAULT 0,
    lan_rx_bytes INTEGER NOT NULL DEFAULT 0,
    lan_tx_bytes INTEGER NOT NULL DEFAULT 0,
    wan_rx_packets INTEGER NOT NULL DEFAULT 0,
    wan_tx_packets INTEGER NOT NULL DEFAULT 0,
    lan_rx_packets INTEGER NOT NULL DEFAULT 0,
    lan_tx_packets INTEGER NOT NULL DEFAULT 0,
    active_devices_max INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;

CREATE TABLE traffic_device_1m (
    ip TEXT NOT NULL,
    bucket INTEGER NOT NULL,
    wan_rx_bytes INTEGER NOT NULL DEFAULT 0,
    wan_tx_bytes INTEGER NOT NULL DEFAULT 0,
    lan_rx_bytes INTEGER NOT NULL DEFAULT 0,
    lan_tx_bytes INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (ip, bucket)
) WITHOUT ROWID;

CREATE INDEX idx_traffic_device_1m_bucket ON traffic_device_1m(bucket);

CREATE TABLE traffic_device_5m (
    ip TEXT NOT NULL,
    bucket INTEGER NOT NULL,
    wan_rx_bytes INTEGER NOT NULL DEFAULT 0,
    wan_tx_bytes INTEGER NOT NULL DEFAULT 0,
    lan_rx_bytes INTEGER NOT NULL DEFAULT 0,
    lan_tx_bytes INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (ip, bucket)
) WITHOUT ROWID;

CREATE INDEX idx_traffic_device_5m_bucket ON traffic_device_5m(bucket);

CREATE TABLE traffic_device_1h (
    ip TEXT NOT NULL,
    bucket INTEGER NOT NULL,
    wan_rx_bytes INTEGER NOT NULL DEFAULT 0,
    wan_tx_bytes INTEGER NOT NULL DEFAULT 0,
    lan_rx_bytes INTEGER NOT NULL DEFAULT 0,
    lan_tx_bytes INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (ip, bucket)
) WITHOUT ROWID;

CREATE INDEX idx_traffic_device_1h_bucket ON traffic_device_1h(bucket);

CREATE TABLE traffic_device_proto_5m (
    ip TEXT NOT NULL,
    protocol TEXT NOT NULL,
    bucket INTEGER NOT NULL,
    rx_bytes INTEGER NOT NULL DEFAULT 0,
    tx_bytes INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (ip, protocol, bucket)
) WITHOUT ROWID;

CREATE INDEX idx_traffic_device_proto_5m_bucket ON traffic_device_proto_5m(bucket);

CREATE TABLE probe_samples (
    target TEXT NOT NULL,
    probe_type TEXT NOT NULL,
    ts INTEGER NOT NULL,
    is_up INTEGER NOT NULL,
    latency_ms REAL NOT NULL DEFAULT 0,
    jitter_ms REAL NOT NULL DEFAULT 0,
    loss_ratio REAL NOT NULL DEFAULT 0,
    PRIMARY KEY (target, ts)
) WITHOUT ROWID;

CREATE INDEX idx_probe_samples_ts ON probe_samples(ts);

CREATE TABLE internet_status_samples (
    ts INTEGER PRIMARY KEY,
    status_code REAL NOT NULL,
    latency_ms REAL NOT NULL DEFAULT 0,
    jitter_ms REAL NOT NULL DEFAULT 0,
    loss_ratio REAL NOT NULL DEFAULT 0
) WITHOUT ROWID;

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

CREATE TABLE revoked_sessions (
    token_hash TEXT PRIMARY KEY,
    expires_at INTEGER NOT NULL
) WITHOUT ROWID;

CREATE INDEX idx_revoked_sessions_exp ON revoked_sessions(expires_at);

CREATE TABLE events (
    id INTEGER PRIMARY KEY,
    timestamp_unix INTEGER NOT NULL,
    kind TEXT NOT NULL,
    severity TEXT NOT NULL,
    title TEXT NOT NULL,
    message TEXT NOT NULL DEFAULT '',
    target TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_events_ts ON events(timestamp_unix DESC, id DESC);

-- +goose Down
DROP TABLE IF EXISTS events;
DROP TABLE IF EXISTS revoked_sessions;
DROP TABLE IF EXISTS audit_log;
DROP TABLE IF EXISTS tag_schedules;
DROP TABLE IF EXISTS device_overrides;
DROP TABLE IF EXISTS ddns_history;
DROP TABLE IF EXISTS internet_outages;
DROP TABLE IF EXISTS devices;
DROP TABLE IF EXISTS internet_status_samples;
DROP TABLE IF EXISTS probe_samples;
DROP TABLE IF EXISTS traffic_device_proto_5m;
DROP TABLE IF EXISTS traffic_device_1h;
DROP TABLE IF EXISTS traffic_device_5m;
DROP TABLE IF EXISTS traffic_device_1m;
DROP TABLE IF EXISTS traffic_router_1h;
DROP TABLE IF EXISTS traffic_router_5m;
DROP TABLE IF EXISTS traffic_router_1m;
