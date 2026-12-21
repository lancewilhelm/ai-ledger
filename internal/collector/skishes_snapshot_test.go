package collector

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/lancewilhelm/ai-ledger/internal/protocol"
	_ "modernc.org/sqlite"
)

func TestCreateSkishesSnapshotKeepsOnlyConversations(t *testing.T) {
	home := t.TempDir()
	srcPath := filepath.Join(home, "skishes.db")
	src, err := sql.Open("sqlite", srcPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = src.Exec(`
		PRAGMA journal_mode = WAL;
		CREATE TABLE threads (id TEXT PRIMARY KEY, title TEXT NOT NULL, agent_id TEXT NOT NULL, memory_snapshot TEXT);
		CREATE TABLE messages (id TEXT PRIMARY KEY, thread_id TEXT NOT NULL, role TEXT NOT NULL, text TEXT NOT NULL, meta TEXT);
		CREATE VIRTUAL TABLE messages_fts USING fts5(text);
		CREATE TRIGGER messages_fts_insert AFTER INSERT ON messages BEGIN
			INSERT INTO messages_fts(rowid, text) VALUES (new.rowid, new.text);
		END;
		CREATE TABLE people (id TEXT PRIMARY KEY, username TEXT, name TEXT, role TEXT, password_hash TEXT);
		CREATE TABLE scheduled_tasks (id TEXT PRIMARY KEY, name TEXT, agent_id TEXT, person_id TEXT, prompt TEXT, script TEXT);
		CREATE TABLE auth_sessions (id TEXT PRIMARY KEY, token_hash TEXT);
		CREATE TABLE memories (id TEXT PRIMARY KEY, text TEXT);

		INSERT INTO threads VALUES ('t1', 'Dinner', 'cook', 'Lance is vegetarian');
		INSERT INTO messages VALUES ('m1', 't1', 'user', 'hi', NULL);
		INSERT INTO people VALUES ('default', 'lance', 'Lance', 'owner', '$argon2id$secret');
		INSERT INTO scheduled_tasks VALUES ('task1', 'Morning brief', 'cook', 'default', 'private prompt', 'echo hi');
		INSERT INTO auth_sessions VALUES ('s1', 'tokenhash');
		INSERT INTO memories VALUES ('mem1', 'secret memory');
	`)
	if err != nil {
		t.Fatal(err)
	}
	src.Close()

	agentDir := filepath.Join(home, "people", "default", "agents", "cook")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "agent.json"), []byte(`{"name":"Chef","harness":"chatgpt"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	snap, err := CreateSkishesSnapshot(context.Background(), srcPath)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(snap))

	db, err := sql.Open("sqlite", "file:"+snap+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	tables := map[string]bool{}
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		_ = rows.Scan(&name)
		tables[name] = true
	}
	rows.Close()
	for _, want := range []string{"threads", "messages", "people", "scheduled_tasks", "ledger_agents"} {
		if !tables[want] {
			t.Errorf("snapshot lacks table %s", want)
		}
	}
	for _, unwanted := range []string{"auth_sessions", "memories", "messages_fts"} {
		if tables[unwanted] {
			t.Errorf("snapshot should not copy %s", unwanted)
		}
	}

	var text string
	if err := db.QueryRow(`SELECT text FROM messages WHERE id = 'm1'`).Scan(&text); err != nil || text != "hi" {
		t.Errorf("message text = %q, %v", text, err)
	}
	var memory sql.NullString
	if err := db.QueryRow(`SELECT memory_snapshot FROM threads WHERE id = 't1'`).Scan(&memory); err != nil || memory.Valid {
		t.Errorf("memory snapshot should be cleared: %v %v", memory, err)
	}
	for _, check := range []struct{ table, column string }{
		{"people", "password_hash"}, {"people", "username"}, {"scheduled_tasks", "prompt"}, {"scheduled_tasks", "script"},
	} {
		if hasColumn(context.Background(), db, check.table, check.column) {
			t.Errorf("snapshot keeps %s.%s", check.table, check.column)
		}
	}
	var name string
	if err := db.QueryRow(`SELECT name FROM ledger_agents WHERE person_id = 'default' AND agent_id = 'cook'`).Scan(&name); err != nil || name != "Chef" {
		t.Errorf("agent name = %q, %v", name, err)
	}
}

func TestDiscoverSkishes(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "skishes.db"), []byte("SQLite format 3\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Sources: SourcesConfig{
		SkishesDir: home, DisableCodex: true, DisableClaude: true, DisableAG: true, DisableT3: true,
		DisableHermes: true, DisableZed: true, DisableVSCode: true, DisableCopilot: true,
	}}
	files, err := Discover(cfg)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range files {
		if f.Source == protocol.SourceSkishes {
			found = f.RelPath == "skishes.db.zst" && f.FileKind == protocol.FileKindSQLiteSnapshot
		}
	}
	if !found {
		t.Error("Skishes database was not discovered as a SQLite snapshot")
	}

	cfg.Sources.DisableSkishes = true
	files, err = Discover(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Source == protocol.SourceSkishes {
			t.Error("disable_skishes should skip the Skishes database")
		}
	}
}
