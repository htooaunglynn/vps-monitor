CREATE TABLE metric_snapshots (
    id INTEGER PRIMARY KEY,
    server_id TEXT NOT NULL,
    source TEXT NOT NULL,
    slot_utc INTEGER NOT NULL,
    observed_at INTEGER NOT NULL,
    received_at INTEGER NOT NULL,
    cpu_percent REAL NOT NULL CHECK (cpu_percent BETWEEN 0 AND 100),
    memory_total_bytes INTEGER NOT NULL CHECK (memory_total_bytes > 0),
    memory_available_bytes INTEGER NOT NULL CHECK (memory_available_bytes BETWEEN 0 AND memory_total_bytes),
    mount TEXT NOT NULL CHECK (mount = '/'),
    disk_used_bytes INTEGER NOT NULL CHECK (disk_used_bytes >= 0),
    disk_available_bytes INTEGER NOT NULL CHECK (disk_available_bytes >= 0),
    CHECK (disk_used_bytes + disk_available_bytes > 0),
    UNIQUE (server_id, source, slot_utc, mount)
) STRICT;
CREATE INDEX snapshots_time ON metric_snapshots(observed_at);

CREATE TABLE alerts (
    id INTEGER PRIMARY KEY,
    server_id TEXT NOT NULL,
    source TEXT NOT NULL,
    rule TEXT NOT NULL,
    subject TEXT NOT NULL,
    peak_severity TEXT NOT NULL CHECK (peak_severity IN ('warning', 'critical')),
    opened_at INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL,
    resolved_at INTEGER,
    last_value REAL NOT NULL
) STRICT;
CREATE UNIQUE INDEX alerts_open ON alerts(server_id, source, rule, subject)
    WHERE resolved_at IS NULL;

CREATE TABLE notification_logs (
    id INTEGER PRIMARY KEY,
    event_key TEXT NOT NULL,
    alert_id INTEGER REFERENCES alerts(id),
    destination_alias TEXT NOT NULL,
    safe_payload TEXT NOT NULL,
    state TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at INTEGER,
    lease_until INTEGER,
    sent_at INTEGER,
    completed_at INTEGER,
    last_error_code TEXT,
    UNIQUE (event_key, destination_alias)
) STRICT;
CREATE INDEX notifications_due ON notification_logs(state, next_attempt_at);
CREATE INDEX notifications_completed ON notification_logs(COALESCE(completed_at,sent_at)) WHERE state IN ('sent','skipped');

CREATE TABLE settings (
    key TEXT PRIMARY KEY CHECK (key IN ('disk_recovery', 'disk_warning', 'disk_critical')),
    value_json TEXT NOT NULL CHECK (json_valid(value_json)),
    updated_at INTEGER NOT NULL
) STRICT;
