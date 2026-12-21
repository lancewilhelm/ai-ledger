package collector

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// skishesTables are the Skishes tables copied whole into the slim snapshot. They hold the
// conversations, the per-answer usage metadata, and attachment metadata.
var skishesTables = []string{"threads", "messages", "attachments"}

// skishesProjections copy only the named columns of tables that also hold credentials or
// private settings. The people table keeps password hashes, and scheduled tasks keep
// prompts and scripts, so only names and ids leave the host.
var skishesProjections = []struct {
	table   string
	columns []string
}{
	{"people", []string{"id", "name", "role"}},
	{"scheduled_tasks", []string{"id", "name", "agent_id", "person_id"}},
}

// CreateSkishesSnapshot extracts the conversation and usage tables of a Skishes host's
// skishes.db into a compact SQLite file. It leaves out sign-in sessions, password hashes,
// push subscriptions, memories, outside reads, saved model context, and bot settings.
// Agent names live in agent.json files rather than the database, so the snapshot also
// gets a ledger_agents table built from people/<person>/agents/<agent>/agent.json.
// Caller is responsible for removing filepath.Dir(returnedPath).
func CreateSkishesSnapshot(ctx context.Context, srcDB string) (string, error) {
	tmpDir, err := os.MkdirTemp("", "ai-ledger-skishes-*")
	if err != nil {
		return "", err
	}
	dstPath, err := writeSkishesSnapshot(ctx, srcDB, filepath.Join(tmpDir, "skishes.db"))
	if err != nil {
		os.RemoveAll(tmpDir)
		return "", err
	}
	return dstPath, nil
}

func writeSkishesSnapshot(ctx context.Context, srcDB, dstPath string) (string, error) {
	dst, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_pragma=busy_timeout(10000)&_pragma=journal_mode(OFF)&_pragma=synchronous(OFF)", dstPath))
	if err != nil {
		return "", err
	}
	defer dst.Close()
	dst.SetMaxOpenConns(1)

	srcURI := fmt.Sprintf("file:%s?mode=ro", strings.ReplaceAll(srcDB, "'", "''"))
	if _, err := dst.ExecContext(ctx, fmt.Sprintf("ATTACH DATABASE '%s' AS src", srcURI)); err != nil {
		return "", fmt.Errorf("attach skishes db: %w", err)
	}

	// Read every source table and its columns inside one transaction, so that threads and
	// messages come from the same moment of a host that keeps writing.
	if _, err := dst.ExecContext(ctx, "BEGIN"); err != nil {
		return "", err
	}
	defer func() { _, _ = dst.Exec("ROLLBACK") }()

	createSQL := make(map[string]string)
	rows, err := dst.QueryContext(ctx, `SELECT name, sql FROM src.sqlite_master WHERE type = 'table' AND sql IS NOT NULL`)
	if err != nil {
		return "", fmt.Errorf("list skishes tables: %w", err)
	}
	for rows.Next() {
		var name, stmt string
		if rows.Scan(&name, &stmt) == nil {
			createSQL[name] = stmt
		}
	}
	rows.Close()

	if _, ok := createSQL["messages"]; !ok {
		return "", fmt.Errorf("no messages table in %s", srcDB)
	}
	for _, tbl := range skishesTables {
		stmt, ok := createSQL[tbl]
		if !ok {
			continue
		}
		if _, err := dst.ExecContext(ctx, stmt); err != nil {
			return "", fmt.Errorf("create table %s: %w", tbl, err)
		}
		q := quoteIdent(tbl)
		if _, err := dst.ExecContext(ctx, fmt.Sprintf("INSERT INTO main.%s SELECT * FROM src.%s", q, q)); err != nil {
			return "", fmt.Errorf("copy table %s: %w", tbl, err)
		}
	}
	// A thread's memory snapshot repeats the agent's memories, which stay on the host.
	if hasColumn(ctx, dst, "threads", "memory_snapshot") {
		if _, err := dst.ExecContext(ctx, "UPDATE main.threads SET memory_snapshot = NULL"); err != nil {
			return "", err
		}
	}

	for _, p := range skishesProjections {
		if _, ok := createSQL[p.table]; !ok {
			continue
		}
		var cols []string
		for _, c := range p.columns {
			if hasColumn(ctx, dst, "src."+p.table, c) {
				cols = append(cols, quoteIdent(c))
			}
		}
		if len(cols) == 0 {
			continue
		}
		stmt := fmt.Sprintf("CREATE TABLE main.%s AS SELECT %s FROM src.%s", quoteIdent(p.table), strings.Join(cols, ", "), quoteIdent(p.table))
		if _, err := dst.ExecContext(ctx, stmt); err != nil {
			return "", fmt.Errorf("copy %s: %w", p.table, err)
		}
	}

	if _, err := dst.ExecContext(ctx, `CREATE TABLE main.ledger_agents (person_id TEXT NOT NULL, agent_id TEXT NOT NULL, name TEXT NOT NULL, PRIMARY KEY (person_id, agent_id))`); err != nil {
		return "", err
	}
	for _, a := range readSkishesAgentNames(filepath.Dir(srcDB)) {
		if _, err := dst.ExecContext(ctx, `INSERT OR REPLACE INTO main.ledger_agents VALUES (?, ?, ?)`, a.personID, a.agentID, a.name); err != nil {
			return "", err
		}
	}

	if _, err := dst.ExecContext(ctx, "COMMIT"); err != nil {
		return "", err
	}
	if _, err := dst.ExecContext(ctx, "DETACH DATABASE src"); err != nil {
		return "", err
	}
	if err := dst.Close(); err != nil {
		return "", fmt.Errorf("close skishes snapshot: %w", err)
	}
	return dstPath, nil
}

type skishesAgentName struct{ personID, agentID, name string }

// readSkishesAgentNames reads each agent's display name from its agent.json. An agent
// whose file is missing or unreadable is skipped; the parser falls back to its id.
func readSkishesAgentNames(home string) []skishesAgentName {
	matches, _ := filepath.Glob(filepath.Join(home, "people", "*", "agents", "*", "agent.json"))
	var out []skishesAgentName
	for _, path := range matches {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var settings struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &settings) != nil || strings.TrimSpace(settings.Name) == "" {
			continue
		}
		agentDir := filepath.Dir(path)
		out = append(out, skishesAgentName{
			personID: filepath.Base(filepath.Dir(filepath.Dir(agentDir))),
			agentID:  filepath.Base(agentDir),
			name:     strings.TrimSpace(settings.Name),
		})
	}
	return out
}

func hasColumn(ctx context.Context, db *sql.DB, table, column string) bool {
	schema, name := "main", table
	if i := strings.IndexByte(table, '.'); i >= 0 {
		schema, name = table[:i], table[i+1:]
	}
	var one int
	err := db.QueryRowContext(ctx, "SELECT 1 FROM pragma_table_info(?, ?) WHERE name = ?", name, schema, column).Scan(&one)
	return err == nil
}

func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}
