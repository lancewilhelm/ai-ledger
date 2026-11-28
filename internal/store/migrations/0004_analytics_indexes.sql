-- Migration v4: covering and timestamp indexes for Overview & Wrapped analytics queries.
-- Keeps tool_calls, messages, and limit queries off the large JSON/text main table pages.

CREATE INDEX IF NOT EXISTS idx_tool_calls_analytics
	ON tool_calls(session_id, timestamp, tool_name, is_error);

CREATE INDEX IF NOT EXISTS idx_messages_analytics
	ON messages(session_id, ordinal, role, timestamp, model);

CREATE INDEX IF NOT EXISTS idx_rate_limits_ts
	ON rate_limit_snapshots(timestamp);

CREATE INDEX IF NOT EXISTS idx_limit_readings_ts
	ON limit_readings(timestamp);

CREATE INDEX IF NOT EXISTS idx_limit_events_ts
	ON limit_events(timestamp);
