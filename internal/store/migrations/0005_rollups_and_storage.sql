-- Migration v5: pre-aggregated analytics rollups, narrow usage_events storage,
-- missing timestamp indexes, and one-time legacy rate_limit_snapshots backfill.

CREATE INDEX IF NOT EXISTS idx_raw_files_updated_at
	ON raw_files(updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_devices_last_seen
	ON devices(last_seen_at DESC);

CREATE INDEX IF NOT EXISTS idx_sessions_ended_started
	ON sessions(ended_at, started_at);

-- Move bulky raw_usage_json payloads into a sidecar table so usage_events pages stay compact.
CREATE TABLE IF NOT EXISTS usage_event_raw (
	usage_event_id TEXT PRIMARY KEY REFERENCES usage_events(id) ON DELETE CASCADE,
	raw_usage_json TEXT NOT NULL DEFAULT ''
);

INSERT OR IGNORE INTO usage_event_raw (usage_event_id, raw_usage_json)
SELECT id, raw_usage_json FROM usage_events WHERE raw_usage_json != '';

UPDATE usage_events SET raw_usage_json = '' WHERE raw_usage_json != '';

-- Covering index for ListUsageEventsForAnalytics so range scans stay off main table pages.
CREATE INDEX IF NOT EXISTS idx_usage_events_analytics
	ON usage_events(
		timestamp, session_id, device_id, harness, model, effort, service_tier,
		input_tokens, cached_input_tokens, cache_write_5m_tokens, cache_write_1h_tokens,
		output_tokens, reasoning_tokens, estimated_cost_usd, id
	);

-- Per-session UTC-hour usage rollup for Overview, Breakdown, Timeseries, and Observed Models.
CREATE TABLE IF NOT EXISTS session_usage_hourly (
	session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	hour_utc TEXT NOT NULL,
	device_id TEXT NOT NULL,
	harness TEXT NOT NULL,
	model TEXT NOT NULL,
	effort TEXT NOT NULL,
	event_count INTEGER NOT NULL DEFAULT 0,
	api_call_count INTEGER NOT NULL DEFAULT 0,
	input_tokens INTEGER NOT NULL DEFAULT 0,
	cached_input_tokens INTEGER NOT NULL DEFAULT 0,
	cache_write_5m_tokens INTEGER NOT NULL DEFAULT 0,
	cache_write_1h_tokens INTEGER NOT NULL DEFAULT 0,
	output_tokens INTEGER NOT NULL DEFAULT 0,
	reasoning_tokens INTEGER NOT NULL DEFAULT 0,
	estimated_cost_usd REAL NOT NULL DEFAULT 0,
	PRIMARY KEY (session_id, hour_utc, model, effort)
);
CREATE INDEX IF NOT EXISTS idx_suh_hour ON session_usage_hourly(hour_utc);
CREATE INDEX IF NOT EXISTS idx_suh_device_hour ON session_usage_hourly(device_id, hour_utc);
CREATE INDEX IF NOT EXISTS idx_suh_harness_hour ON session_usage_hourly(harness, hour_utc);
CREATE INDEX IF NOT EXISTS idx_suh_model_hour ON session_usage_hourly(model, hour_utc);

INSERT OR REPLACE INTO session_usage_hourly (
	session_id, hour_utc, device_id, harness, model, effort,
	event_count, api_call_count,
	input_tokens, cached_input_tokens, cache_write_5m_tokens, cache_write_1h_tokens,
	output_tokens, reasoning_tokens, estimated_cost_usd
)
SELECT
	u.session_id,
	strftime('%Y-%m-%dT%H:00:00Z', u.timestamp) AS hour_utc,
	MIN(u.device_id),
	MIN(u.harness),
	u.model,
	u.effort,
	COUNT(*),
	COUNT(NULLIF(u.harness, 'zed')),
	COALESCE(SUM(u.input_tokens), 0),
	COALESCE(SUM(u.cached_input_tokens), 0),
	COALESCE(SUM(u.cache_write_5m_tokens), 0),
	COALESCE(SUM(u.cache_write_1h_tokens), 0),
	COALESCE(SUM(u.output_tokens), 0),
	COALESCE(SUM(u.reasoning_tokens), 0),
	COALESCE(SUM(u.estimated_cost_usd), 0)
FROM usage_events u
WHERE u.timestamp != '' AND strftime('%Y-%m-%dT%H:00:00Z', u.timestamp) IS NOT NULL
GROUP BY u.session_id, hour_utc, u.model, u.effort;

-- Pre-aggregated per-session tool call counts.
CREATE TABLE IF NOT EXISTS session_tool_counts (
	session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	tool_name TEXT NOT NULL,
	call_count INTEGER NOT NULL DEFAULT 0,
	error_count INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (session_id, tool_name)
);
CREATE INDEX IF NOT EXISTS idx_stc_tool ON session_tool_counts(tool_name);

INSERT OR REPLACE INTO session_tool_counts (session_id, tool_name, call_count, error_count)
SELECT
	session_id,
	COALESCE(NULLIF(tool_name, ''), 'unknown') AS tool,
	COUNT(*),
	COALESCE(SUM(is_error), 0)
FROM tool_calls
GROUP BY session_id, tool;

-- Pre-computed per-session turn durations for Wrapped turn analytics.
CREATE TABLE IF NOT EXISTS session_turns (
	session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	ordinal INTEGER NOT NULL,
	started_at TEXT NOT NULL,
	duration_ms INTEGER NOT NULL,
	model TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (session_id, ordinal)
);
CREATE INDEX IF NOT EXISTS idx_session_turns_started ON session_turns(started_at);

INSERT OR REPLACE INTO session_turns (session_id, ordinal, started_at, duration_ms, model)
WITH ordered AS (
	SELECT
		m.session_id,
		m.ordinal,
		m.role,
		COALESCE(NULLIF(m.model, ''), s.model_primary) AS eff_model,
		m.timestamp,
		SUM(CASE WHEN m.role = 'user' THEN 1 ELSE 0 END)
			OVER (PARTITION BY m.session_id ORDER BY m.ordinal ASC) AS turn_ord
	FROM messages m
	JOIN sessions s ON s.id = m.session_id
	WHERE m.timestamp IS NOT NULL AND m.timestamp != ''
	  AND m.role IN ('user', 'assistant')
),
grouped AS (
	SELECT
		session_id,
		turn_ord,
		MIN(CASE WHEN role = 'user' THEN timestamp END) AS started_at,
		MAX(CASE WHEN role = 'assistant' THEN timestamp END) AS ended_at,
		SUM(CASE WHEN role = 'assistant' THEN 1 ELSE 0 END) AS asst_count,
		MIN(CASE WHEN role = 'assistant' AND eff_model != '' THEN printf('%010d:', ordinal) || eff_model END) AS first_model_key
	FROM ordered
	WHERE turn_ord > 0
	GROUP BY session_id, turn_ord
),
measured AS (
	SELECT
		session_id,
		turn_ord,
		started_at,
		CAST(ROUND((julianday(ended_at) - julianday(started_at)) * 86400000.0) AS INTEGER) AS duration_ms,
		COALESCE(CASE WHEN first_model_key IS NOT NULL THEN substr(first_model_key, 12) END, '') AS model
	FROM grouped
	WHERE started_at IS NOT NULL
	  AND ended_at IS NOT NULL
	  AND asst_count > 0
	  AND ended_at > started_at
)
SELECT session_id, turn_ord, started_at, duration_ms, model
FROM measured
WHERE duration_ms >= 1000 AND duration_ms <= 14400000;

-- One-time backfill of legacy pre-v3 Codex rate_limit_snapshots into limit_readings
-- so query paths do not have to run json_extract over rate_limit_snapshots on every request.
WITH existing_codex_sessions AS MATERIALIZED (
	SELECT DISTINCT session_id
	FROM limit_readings
	WHERE provider = 'codex' AND session_id != ''
),
legacy_rows AS MATERIALIZED (
	SELECT
		r.id,
		r.device_id,
		COALESCE(s.source_file_id, '') AS source_file_id,
		r.session_id,
		r.timestamp,
		COALESCE(NULLIF(lower(trim(r.limit_id)), ''), 'codex') AS lid,
		lower(trim(r.plan_type)) AS plan_type,
		r.primary_used_pct,
		r.secondary_used_pct,
		CAST(CASE
			WHEN COALESCE(CASE WHEN json_valid(r.raw_json) THEN COALESCE(json_extract(r.raw_json, '$.primary.window_minutes'), json_extract(r.raw_json, '$.primary.window_duration_mins')) END, 300) > 0
			THEN COALESCE(CASE WHEN json_valid(r.raw_json) THEN COALESCE(json_extract(r.raw_json, '$.primary.window_minutes'), json_extract(r.raw_json, '$.primary.window_duration_mins')) END, 300)
			ELSE 300
		END AS INTEGER) AS p1_mins,
		CASE WHEN json_valid(r.raw_json) THEN json_extract(r.raw_json, '$.primary.resets_at') END AS p1_reset,
		CAST(CASE
			WHEN COALESCE(CASE WHEN json_valid(r.raw_json) THEN COALESCE(json_extract(r.raw_json, '$.secondary.window_minutes'), json_extract(r.raw_json, '$.secondary.window_duration_mins')) END, 10080) > 0
			THEN COALESCE(CASE WHEN json_valid(r.raw_json) THEN COALESCE(json_extract(r.raw_json, '$.secondary.window_minutes'), json_extract(r.raw_json, '$.secondary.window_duration_mins')) END, 10080)
			ELSE 10080
		END AS INTEGER) AS p2_mins,
		CASE WHEN json_valid(r.raw_json) THEN json_extract(r.raw_json, '$.secondary.resets_at') END AS p2_reset
	FROM rate_limit_snapshots r
	LEFT JOIN sessions s ON s.id = r.session_id
	WHERE r.timestamp != ''
	  AND (r.session_id = '' OR r.session_id NOT IN (SELECT session_id FROM existing_codex_sessions))
)
INSERT OR IGNORE INTO limit_readings (
	id, device_id, source_file_id, session_id, timestamp, provider,
	limit_id, window_name, used_percent, resets_at, plan_type, source
)
SELECT
	id || ':p',
	device_id,
	source_file_id,
	session_id,
	timestamp,
	'codex',
	lid,
	lid || ':' || p1_mins || 'm',
	primary_used_pct,
	CASE
		WHEN typeof(p1_reset) IN ('integer', 'real') AND p1_reset > 0
		THEN strftime('%Y-%m-%dT%H:%M:%SZ',
			CASE
				WHEN p1_reset > 1e14 THEN p1_reset / 1e6
				WHEN p1_reset > 1e11 THEN p1_reset / 1e3
				ELSE p1_reset
			END, 'unixepoch')
		WHEN typeof(p1_reset) = 'text' AND p1_reset != ''
		THEN p1_reset
		ELSE NULL
	END,
	plan_type,
	'codex-rollout'
FROM legacy_rows
WHERE primary_used_pct IS NOT NULL
UNION ALL
SELECT
	id || ':s',
	device_id,
	source_file_id,
	session_id,
	timestamp,
	'codex',
	lid,
	lid || ':' || p2_mins || 'm',
	secondary_used_pct,
	CASE
		WHEN typeof(p2_reset) IN ('integer', 'real') AND p2_reset > 0
		THEN strftime('%Y-%m-%dT%H:%M:%SZ',
			CASE
				WHEN p2_reset > 1e14 THEN p2_reset / 1e6
				WHEN p2_reset > 1e11 THEN p2_reset / 1e3
				ELSE p2_reset
			END, 'unixepoch')
		WHEN typeof(p2_reset) = 'text' AND p2_reset != ''
		THEN p2_reset
		ELSE NULL
	END,
	plan_type,
	'codex-rollout'
FROM legacy_rows
WHERE secondary_used_pct IS NOT NULL;
