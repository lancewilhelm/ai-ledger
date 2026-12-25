-- User-edited energy estimation factors (v7).
-- Holds at most one row. The built-in defaults apply while the table is empty.

CREATE TABLE IF NOT EXISTS energy_settings (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	settings_json TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
