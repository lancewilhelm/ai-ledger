package collector

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestOpenCodeSnapshotLeavesSecretsBehind(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "opencode.db")
	db, err := sql.Open("sqlite", src)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		PRAGMA journal_mode=WAL;
		CREATE TABLE project (id TEXT, worktree TEXT, vcs TEXT, name TEXT, commands TEXT, sandboxes TEXT);
		CREATE TABLE session_v2 (id TEXT, project_id TEXT, parent_id TEXT, directory TEXT, title TEXT, version TEXT,
			agent TEXT, model TEXT, cost REAL, tokens_input INT, tokens_output INT, tokens_reasoning INT,
			tokens_cache_read INT, tokens_cache_write INT, time_created INT, time_updated INT, time_archived INT,
			permission TEXT, share_url TEXT);
		CREATE TABLE session_message (id TEXT, session_id TEXT, type TEXT, seq INT, time_created INT, time_updated INT, data TEXT);
		CREATE TABLE session_part (message_id TEXT, session_id TEXT, ordinal INT, type TEXT, call_id TEXT, time_created INT, time_updated INT, data TEXT);
		CREATE TABLE credential (id TEXT, secret TEXT);
		CREATE TABLE env_secret (name TEXT, value TEXT);
		CREATE TABLE account (id TEXT, token TEXT);
		CREATE TABLE kv (key TEXT, value TEXT);
		INSERT INTO project VALUES ('p1', '/w', 'git', 'W', 'rm -rf', '[]');
		INSERT INTO session_v2 VALUES ('s1','p1',NULL,'/w','T','2','build','{}',0,0,0,0,0,0,1,2,NULL,'{"allow":1}','https://share');
		INSERT INTO session_message VALUES ('m1','s1','user',1,1,1,'{"text":"hi"}');
		INSERT INTO session_part VALUES ('m1','s1',0,'text',NULL,1,1,'{"type":"text","text":"hi"}');
		INSERT INTO credential VALUES ('c1','sk-secret');
		INSERT INTO env_secret VALUES ('KEY','v');
		INSERT INTO account VALUES ('a','t');
		INSERT INTO kv VALUES ('k','v');
	`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}

	snap, err := CreateOpenCodeSnapshot(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(snap))

	out, err := sql.Open("sqlite", "file:"+snap+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	tables := map[string]bool{}
	rows, err := out.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		tables[n] = true
	}
	rows.Close()
	for _, want := range []string{"session_v2", "session_message", "session_part", "project"} {
		if !tables[want] {
			t.Errorf("snapshot is missing %s", want)
		}
	}
	for _, secret := range []string{"credential", "env_secret", "account", "kv"} {
		if tables[secret] {
			t.Errorf("snapshot leaked table %s", secret)
		}
	}
	ctx := context.Background()
	for _, c := range []struct{ table, column string }{{"session_v2", "permission"}, {"session_v2", "share_url"}, {"project", "commands"}} {
		if hasColumn(ctx, out, c.table, c.column) {
			t.Errorf("snapshot kept %s.%s", c.table, c.column)
		}
	}
	var n int
	if err := out.QueryRow(`SELECT COUNT(*) FROM session_message`).Scan(&n); err != nil || n != 1 {
		t.Errorf("session_message rows = %d, err %v", n, err)
	}
}

func TestDiscoverOpenCode(t *testing.T) {
	cfg := fixtureConfig(t)
	dir := filepath.Join(t.TempDir(), "opencode")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "opencode.db"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.Sources.OpenCodeDir = dir
	if got := discoveredSources(t, cfg)["opencode"]; got != 1 {
		t.Fatalf("opencode files = %d, want 1", got)
	}
	if err := SetHarnesses(&cfg.Sources, []string{"opencode"}, false); err != nil {
		t.Fatal(err)
	}
	if got := discoveredSources(t, cfg)["opencode"]; got != 0 {
		t.Fatalf("disabled opencode files = %d, want 0", got)
	}
}
