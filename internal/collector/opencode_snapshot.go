package collector

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// openCodeProjections are the only OpenCode tables and columns that leave the host.
// opencode.db also keeps credentials, environment secrets, accounts, key-value
// settings, and blobs, none of which are copied.
var openCodeProjections = []struct {
	table   string
	columns []string
}{
	{"session_v2", []string{
		"id", "project_id", "parent_id", "directory", "title", "version", "agent", "model",
		"cost", "tokens_input", "tokens_output", "tokens_reasoning", "tokens_cache_read", "tokens_cache_write",
		"time_created", "time_updated", "time_archived",
	}},
	{"session_message", []string{"id", "session_id", "type", "seq", "time_created", "time_updated", "data"}},
	{"session_part", []string{"message_id", "session_id", "ordinal", "type", "call_id", "time_created", "time_updated", "data"}},
	{"project", []string{"id", "worktree", "vcs", "name"}},
}

// CreateOpenCodeSnapshot extracts the session, message, part, and project tables of an
// OpenCode V2 opencode.db into a compact SQLite file.
// Caller is responsible for removing filepath.Dir(returnedPath).
func CreateOpenCodeSnapshot(ctx context.Context, srcDB string) (string, error) {
	tmpDir, err := os.MkdirTemp("", "ai-ledger-opencode-*")
	if err != nil {
		return "", err
	}
	dstPath, err := writeOpenCodeSnapshot(ctx, srcDB, filepath.Join(tmpDir, "opencode.db"))
	if err != nil {
		os.RemoveAll(tmpDir)
		return "", err
	}
	return dstPath, nil
}

func writeOpenCodeSnapshot(ctx context.Context, srcDB, dstPath string) (string, error) {
	dst, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_pragma=busy_timeout(10000)&_pragma=journal_mode(OFF)&_pragma=synchronous(OFF)", dstPath))
	if err != nil {
		return "", err
	}
	defer dst.Close()
	dst.SetMaxOpenConns(1)

	srcURI := fmt.Sprintf("file:%s?mode=ro", strings.ReplaceAll(srcDB, "'", "''"))
	if _, err := dst.ExecContext(ctx, fmt.Sprintf("ATTACH DATABASE '%s' AS src", srcURI)); err != nil {
		return "", fmt.Errorf("attach opencode db: %w", err)
	}
	// One read transaction, so sessions and messages come from the same moment.
	if _, err := dst.ExecContext(ctx, "BEGIN"); err != nil {
		return "", err
	}
	defer func() { _, _ = dst.Exec("ROLLBACK") }()

	if !hasColumn(ctx, dst, "src.session_v2", "id") {
		return "", fmt.Errorf("no session_v2 table in %s (only OpenCode V2 databases are supported)", srcDB)
	}
	for _, p := range openCodeProjections {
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

	if _, err := dst.ExecContext(ctx, "COMMIT"); err != nil {
		return "", err
	}
	if _, err := dst.ExecContext(ctx, "DETACH DATABASE src"); err != nil {
		return "", err
	}
	if err := dst.Close(); err != nil {
		return "", fmt.Errorf("close opencode snapshot: %w", err)
	}
	return dstPath, nil
}
