-- Migration v3: per-response timing sidecar table and unified plan-limit tables.
-- Uses IF NOT EXISTS so pre-versioned DB bootstrap remains idempotent.

CREATE TABLE IF NOT EXISTS usage_event_timing (
	usage_event_id TEXT PRIMARY KEY REFERENCES usage_events(id) ON DELETE CASCADE,
	wait_ms INTEGER NOT NULL DEFAULT 0,
	ttft_ms INTEGER NOT NULL DEFAULT 0,
	think_ms INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS limit_readings (
	id TEXT PRIMARY KEY,
	device_id TEXT NOT NULL REFERENCES devices(id),
	source_file_id TEXT NOT NULL DEFAULT '',
	session_id TEXT NOT NULL DEFAULT '',
	timestamp TEXT NOT NULL,
	provider TEXT NOT NULL,
	limit_id TEXT NOT NULL DEFAULT '',
	window_name TEXT NOT NULL,
	used_percent REAL NOT NULL,
	resets_at TEXT,
	plan_type TEXT NOT NULL DEFAULT '',
	source TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_limit_readings_series ON limit_readings(provider, window_name, timestamp);
CREATE INDEX IF NOT EXISTS idx_limit_readings_file ON limit_readings(source_file_id);
CREATE INDEX IF NOT EXISTS idx_limit_readings_device ON limit_readings(device_id);

CREATE TABLE IF NOT EXISTS limit_events (
	id TEXT PRIMARY KEY,
	device_id TEXT NOT NULL REFERENCES devices(id),
	source_file_id TEXT NOT NULL DEFAULT '',
	session_id TEXT NOT NULL DEFAULT '',
	timestamp TEXT NOT NULL,
	provider TEXT NOT NULL,
	window_name TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL,
	resets_at TEXT,
	model TEXT NOT NULL DEFAULT '',
	plan_type TEXT NOT NULL DEFAULT '',
	harness TEXT NOT NULL DEFAULT '',
	attempts INTEGER NOT NULL DEFAULT 1,
	source TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_limit_events_provider_ts ON limit_events(provider, timestamp);
CREATE INDEX IF NOT EXISTS idx_limit_events_file ON limit_events(source_file_id);
