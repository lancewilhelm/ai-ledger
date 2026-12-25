package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func openRawForTest(dbPath string) (*sql.DB, error) {
	return sql.Open("sqlite", "file:"+dbPath+"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)")
}

func TestOpenSQLiteAppliesVersionedMigrations(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "ai-ledger.sqlite")

	s, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite fresh: %v", err)
	}
	res := s.MigrationResult()
	if res.Applied != 7 || res.CurrentVersion != 7 {
		t.Fatalf("expected 7 applied migrations at v7, got %+v", res)
	}
	if res.BackupPath != "" {
		t.Fatalf("expected no backup on fresh db, got %q", res.BackupPath)
	}
	_ = s.Close()

	// Re-opening should be a no-op.
	s2, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite reopen: %v", err)
	}
	defer s2.Close()
	if got := s2.MigrationResult(); got.Applied != 0 || got.CurrentVersion != 7 {
		t.Fatalf("expected 0 applied on reopen, got %+v", got)
	}
}

func TestMigrateUpgradesExistingDBWithBackupAndRollback(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "ai-ledger.sqlite")
	s, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer s.Close()

	// Insert a device row so we can verify data survives upgrades and rollbacks.
	if _, err := s.CreateDevice(context.Background(), "macbook", "macbook.local", "darwin", "arm64", "hash-1"); err != nil {
		t.Fatalf("CreateDevice: %v", err)
	}

	v1SQL, err := embeddedMigrationsFS.ReadFile("migrations/0001_initial_schema.sql")
	if err != nil {
		t.Fatalf("read v1 migration: %v", err)
	}
	v2SQL, err := embeddedMigrationsFS.ReadFile("migrations/0002_pricing_overrides.sql")
	if err != nil {
		t.Fatalf("read v2 migration: %v", err)
	}
	v3SQL, err := embeddedMigrationsFS.ReadFile("migrations/0003_limits_and_timing.sql")
	if err != nil {
		t.Fatalf("read v3 migration: %v", err)
	}
	v4SQL, err := embeddedMigrationsFS.ReadFile("migrations/0004_analytics_indexes.sql")
	if err != nil {
		t.Fatalf("read v4 migration: %v", err)
	}
	v5SQL, err := embeddedMigrationsFS.ReadFile("migrations/0005_rollups_and_storage.sql")
	if err != nil {
		t.Fatalf("read v5 migration: %v", err)
	}
	v6SQL, err := embeddedMigrationsFS.ReadFile("migrations/0006_fix_session_turns.sql")
	if err != nil {
		t.Fatalf("read v6 migration: %v", err)
	}
	v7SQL, err := embeddedMigrationsFS.ReadFile("migrations/0007_energy_settings.sql")
	if err != nil {
		t.Fatalf("read v7 migration: %v", err)
	}

	// Simulate adding a v8 migration.
	v8FS := fstest.MapFS{
		"0001_initial_schema.sql":      &fstest.MapFile{Data: v1SQL},
		"0002_pricing_overrides.sql":   &fstest.MapFile{Data: v2SQL},
		"0003_limits_and_timing.sql":   &fstest.MapFile{Data: v3SQL},
		"0004_analytics_indexes.sql":   &fstest.MapFile{Data: v4SQL},
		"0005_rollups_and_storage.sql": &fstest.MapFile{Data: v5SQL},
		"0006_fix_session_turns.sql":   &fstest.MapFile{Data: v6SQL},
		"0007_energy_settings.sql":     &fstest.MapFile{Data: v7SQL},
		"0008_add_device_notes.sql": &fstest.MapFile{
			Data: []byte(`ALTER TABLE devices ADD COLUMN notes TEXT NOT NULL DEFAULT '';`),
		},
	}

	res, err := runMigrations(context.Background(), s.db, dbPath, v8FS)
	if err != nil {
		t.Fatalf("runMigrations v8: %v", err)
	}
	if res.Applied != 1 || res.CurrentVersion != 8 {
		t.Fatalf("expected 1 applied at v8, got %+v", res)
	}
	if res.BackupPath == "" {
		t.Fatalf("expected pre-migration backup file on upgrade")
	}
	if info, err := os.Stat(res.BackupPath); err != nil || info.Size() == 0 {
		t.Fatalf("expected non-empty backup at %s: %v", res.BackupPath, err)
	}

	// Verify existing row survived and new column exists.
	var name, notes string
	if err := s.db.QueryRow(`SELECT name, notes FROM devices WHERE id IS NOT NULL`).Scan(&name, &notes); err != nil {
		t.Fatalf("query upgraded table: %v", err)
	}
	if name != "macbook" || notes != "" {
		t.Fatalf("unexpected row after migration: name=%q notes=%q", name, notes)
	}

	// Simulate a broken v9 migration and confirm it rolls back cleanly without advancing version.
	v9BrokenFS := fstest.MapFS{
		"0001_initial_schema.sql":      v8FS["0001_initial_schema.sql"],
		"0002_pricing_overrides.sql":   v8FS["0002_pricing_overrides.sql"],
		"0003_limits_and_timing.sql":   v8FS["0003_limits_and_timing.sql"],
		"0004_analytics_indexes.sql":   v8FS["0004_analytics_indexes.sql"],
		"0005_rollups_and_storage.sql": v8FS["0005_rollups_and_storage.sql"],
		"0006_fix_session_turns.sql":   v8FS["0006_fix_session_turns.sql"],
		"0007_energy_settings.sql":     v8FS["0007_energy_settings.sql"],
		"0008_add_device_notes.sql":    v8FS["0008_add_device_notes.sql"],
		"0009_broken.sql": &fstest.MapFile{
			Data: []byte(`CREATE TABLE temp_ok (id TEXT); SELECT * FROM nonexistent_table;`),
		},
	}
	if _, err := runMigrations(context.Background(), s.db, dbPath, v9BrokenFS); err == nil {
		t.Fatalf("expected broken v9 migration to fail")
	}
	exists, err := sqliteTableExists(context.Background(), s.db, "temp_ok")
	if err != nil {
		t.Fatalf("check rollback table: %v", err)
	}
	if exists {
		t.Fatalf("expected temp_ok to be rolled back on failed migration")
	}
}

func TestMigrateBootstrapsPreVersionedDB(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.sqlite")
	s, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	if _, err := s.CreateDevice(context.Background(), "legacy-box", "box", "linux", "amd64", "hash-legacy"); err != nil {
		t.Fatalf("CreateDevice: %v", err)
	}
	// Drop schema_migrations to mimic a database created before versioned migrations existed.
	if _, err := s.db.Exec(`DROP TABLE schema_migrations`); err != nil {
		t.Fatalf("drop schema_migrations: %v", err)
	}
	_ = s.Close()

	s2, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("reopen legacy db: %v", err)
	}
	defer s2.Close()

	if got := s2.MigrationResult(); got.Applied != 7 || got.CurrentVersion != 7 {
		t.Fatalf("expected v7 bootstrap, got %+v", got)
	}
	devs, err := s2.ListDevices(context.Background())
	if err != nil || len(devs) != 1 || devs[0].Name != "legacy-box" {
		t.Fatalf("expected legacy device preserved, got %+v (err=%v)", devs, err)
	}
}

func TestMigrationV5BackfillsRollupsAndLegacyRateLimits(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v4.sqlite")

	// Bootstrap a v4-only database first, populate legacy rows, then run v5.
	v1SQL, _ := embeddedMigrationsFS.ReadFile("migrations/0001_initial_schema.sql")
	v2SQL, _ := embeddedMigrationsFS.ReadFile("migrations/0002_pricing_overrides.sql")
	v3SQL, _ := embeddedMigrationsFS.ReadFile("migrations/0003_limits_and_timing.sql")
	v4SQL, _ := embeddedMigrationsFS.ReadFile("migrations/0004_analytics_indexes.sql")
	v4FS := fstest.MapFS{
		"0001_initial_schema.sql":    &fstest.MapFile{Data: v1SQL},
		"0002_pricing_overrides.sql": &fstest.MapFile{Data: v2SQL},
		"0003_limits_and_timing.sql": &fstest.MapFile{Data: v3SQL},
		"0004_analytics_indexes.sql": &fstest.MapFile{Data: v4SQL},
	}

	s, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("init db: %v", err)
	}
	_ = s.Close()
	_ = os.Remove(dbPath)

	// Open raw SQLite via OpenSQLite only after creating v4 schema.
	// Use runMigrations directly on a fresh DB handle.
	rawDB, err := openRawForTest(dbPath)
	if err != nil {
		t.Fatalf("openRawForTest: %v", err)
	}
	if _, err := runMigrations(ctx, rawDB, dbPath, v4FS); err != nil {
		rawDB.Close()
		t.Fatalf("runMigrations v4: %v", err)
	}
	_, err = rawDB.ExecContext(ctx, `
		INSERT INTO devices (id, name, token_hash, created_at) VALUES ('d1', 'mac', 'h1', '2026-11-20T00:00:00Z');
		INSERT INTO raw_files (id, device_id, source, rel_path, file_kind, archive_path, byte_size, parse_status, created_at, updated_at)
			VALUES ('f1', 'd1', 'codex', 'r.jsonl', 'jsonl', 'files/f1', 100, 'parsed', '2026-11-20T00:00:00Z', '2026-11-20T00:00:00Z');
		INSERT INTO sessions (id, native_id, device_id, harness, source_file_id, model_primary, started_at, ended_at, input_tokens, output_tokens, estimated_cost_usd, updated_at)
			VALUES ('s1', 'n1', 'd1', 'codex', 'f1', 'gpt-6.2-sol', '2026-11-20T10:00:00Z', '2026-11-20T10:05:00Z', 1000, 200, 0.25, '2026-11-20T10:05:00Z');
		INSERT INTO messages (id, session_id, ordinal, role, model, timestamp) VALUES
			('m1', 's1', 1, 'user', '', '2026-11-20T10:00:00Z'),
			('m2', 's1', 2, 'assistant', 'gpt-6.2-sol', '2026-11-20T10:01:30Z');
		INSERT INTO tool_calls (id, session_id, ordinal, tool_name, is_error, timestamp) VALUES
			('tc1', 's1', 1, 'Bash', 0, '2026-11-20T10:00:30Z'),
			('tc2', 's1', 2, 'Bash', 1, '2026-11-20T10:01:00Z');
		INSERT INTO usage_events (id, session_id, device_id, harness, model, timestamp, input_tokens, output_tokens, effort, estimated_cost_usd, raw_usage_json)
			VALUES ('u1', 's1', 'd1', 'codex', 'gpt-6.2-sol', '2026-11-20T10:01:30Z', 1000, 200, 'high', 0.25, '{"raw":true}');
		INSERT INTO rate_limit_snapshots (id, device_id, harness, session_id, timestamp, limit_id, plan_type, primary_used_pct, secondary_used_pct, raw_json)
			VALUES ('rl1', 'd1', 'codex', 's1', '2026-11-20T10:01:30Z', 'codex', 'pro', 15.5, 42.0, '{"primary":{"window_minutes":300,"resets_at":1795100000},"secondary":{"window_minutes":10080,"resets_at":"2026-11-27T00:00:00Z"}}');
	`)
	if err != nil {
		rawDB.Close()
		t.Fatalf("seed v4 data: %v", err)
	}
	rawDB.Close()

	// Opening via OpenSQLite should apply v5 to v7 and backfill all rollup tables + legacy rate limits.
	st, err := OpenSQLite(dbPath)
	if err != nil {
		t.Fatalf("OpenSQLite upgrade to v7: %v", err)
	}
	defer st.Close()

	if got := st.MigrationResult(); got.Applied != 3 || got.CurrentVersion != 7 {
		t.Fatalf("expected v5 to v7 applied, got %+v", got)
	}

	// Verify raw_usage_json moved to usage_event_raw and still readable via GetSessionDetail.
	detail, err := st.GetSessionDetail(ctx, "s1")
	if err != nil {
		t.Fatalf("GetSessionDetail: %v", err)
	}
	if len(detail.Usage) != 1 || detail.Usage[0].RawUsageJSON != `{"raw":true}` {
		t.Fatalf("expected raw_usage_json preserved via sidecar, got %+v", detail.Usage)
	}
	var inlineRaw string
	if err := st.db.QueryRow(`SELECT raw_usage_json FROM usage_events WHERE id = 'u1'`).Scan(&inlineRaw); err != nil || inlineRaw != "" {
		t.Fatalf("expected usage_events.raw_usage_json cleared, got %q (err=%v)", inlineRaw, err)
	}

	// Verify session_usage_hourly, session_tool_counts, session_turns, and limit_readings backfill.
	ov, err := st.GetOverview(ctx, QueryFilter{})
	if err != nil {
		t.Fatalf("GetOverview: %v", err)
	}
	if ov.Totals.InputTokens != 1000 || ov.Totals.OutputTokens != 200 || ov.Totals.APICallCount != 1 {
		t.Fatalf("unexpected overview totals after backfill: %+v", ov.Totals)
	}

	tools, err := st.ListTopTools(ctx, QueryFilter{}, 10)
	if err != nil || len(tools) != 1 || tools[0].Tool != "Bash" || tools[0].Calls != 2 || tools[0].Errors != 1 {
		t.Fatalf("unexpected backfilled top tools: %+v (err=%v)", tools, err)
	}

	turns, err := st.ListSessionTurns(ctx, QueryFilter{})
	if err != nil || len(turns) != 1 || turns[0].DurationMs != 90000 || turns[0].Model != "gpt-6.2-sol" {
		t.Fatalf("unexpected backfilled turns: %+v (err=%v)", turns, err)
	}

	readings, err := st.ListLimitReadings(ctx, nil, nil)
	if err != nil || len(readings) != 2 {
		t.Fatalf("expected 2 backfilled limit readings (primary + secondary), got %+v (err=%v)", readings, err)
	}
}
