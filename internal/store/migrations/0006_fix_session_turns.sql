-- Migration v6: rebuild session_turns with ROWS window framing so sessions with
-- duplicate message ordinals do not merge consecutive turns into multi-hour spans.

DELETE FROM session_turns;

INSERT OR REPLACE INTO session_turns (session_id, ordinal, started_at, duration_ms, model)
WITH ordered AS (
	SELECT
		m.session_id,
		m.ordinal,
		m.role,
		COALESCE(NULLIF(m.model, ''), s.model_primary) AS eff_model,
		m.timestamp,
		ROW_NUMBER() OVER (
			PARTITION BY m.session_id
			ORDER BY m.ordinal ASC, m.role ASC, m.timestamp ASC, m.model ASC, m.id ASC
		) AS seq,
		SUM(CASE WHEN m.role = 'user' THEN 1 ELSE 0 END) OVER (
			PARTITION BY m.session_id
			ORDER BY m.ordinal ASC, m.role ASC, m.timestamp ASC, m.model ASC, m.id ASC
			ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW
		) AS turn_ord
	FROM messages m
	JOIN sessions s ON s.id = m.session_id
	WHERE m.timestamp IS NOT NULL AND m.timestamp != ''
	  AND m.role IN ('user', 'assistant')
),
with_start AS (
	SELECT
		session_id,
		turn_ord,
		seq,
		role,
		eff_model,
		timestamp,
		MIN(CASE WHEN role = 'user' THEN timestamp END) OVER (PARTITION BY session_id, turn_ord) AS turn_start
	FROM ordered
	WHERE turn_ord > 0
),
grouped AS (
	SELECT
		session_id,
		turn_ord,
		MIN(turn_start) AS started_at,
		MAX(CASE WHEN role = 'assistant' AND timestamp >= turn_start THEN timestamp END) AS ended_at,
		SUM(CASE WHEN role = 'assistant' AND timestamp >= turn_start THEN 1 ELSE 0 END) AS asst_count,
		MIN(CASE WHEN role = 'assistant' AND timestamp >= turn_start AND eff_model != '' THEN printf('%010d:', seq) || eff_model END) AS first_model_key
	FROM with_start
	WHERE turn_start IS NOT NULL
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
