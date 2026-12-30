package parser

import (
	"context"
	"database/sql"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/lancewilhelm/ai-ledger/internal/pricing"
	"github.com/lancewilhelm/ai-ledger/internal/protocol"
	_ "modernc.org/sqlite"
)

// openCodeFixture builds a slim OpenCode V2 snapshot with a parent session that used a
// Claude alias through a subscription provider and a subagent session on a priced model.
func openCodeFixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
		CREATE TABLE project (id TEXT, worktree TEXT, vcs TEXT, name TEXT);
		CREATE TABLE session_v2 (id TEXT, project_id TEXT, parent_id TEXT, directory TEXT, title TEXT, version TEXT,
			agent TEXT, model TEXT, cost REAL, tokens_input INT, tokens_output INT, tokens_reasoning INT,
			tokens_cache_read INT, tokens_cache_write INT, time_created INT, time_updated INT, time_archived INT);
		CREATE TABLE session_message (id TEXT, session_id TEXT, type TEXT, seq INT, time_created INT, time_updated INT, data TEXT);
		CREATE TABLE session_part (message_id TEXT, session_id TEXT, ordinal INT, type TEXT, call_id TEXT, time_created INT, time_updated INT, data TEXT);

		INSERT INTO project VALUES ('p1', '/home/u/proj', 'git', 'Proj');
		INSERT INTO session_v2 VALUES ('ses_a', 'p1', NULL, '/home/u/proj', '', '2', 'build',
			'{"id":"opus","providerID":"claude-agent","variant":"low"}', 0, 0,0,0,0,0, 1798000000000, 1798000001000, NULL);
		INSERT INTO session_v2 VALUES ('ses_b', 'p1', 'ses_a', '/home/u/proj', 'Subagent', '2', 'explore',
			'{"id":"claude-sonnet-4-5","providerID":"anthropic"}', 0.5, 0,0,0,0,0, 1798000002000, 1798000003000, NULL);

		INSERT INTO session_message VALUES ('m1', 'ses_a', 'user', 1, 1798000000000, 1798000000000,
			'{"time":{"created":1798000000000},"text":"Run hostname please","files":[]}');
		INSERT INTO session_message VALUES ('m2', 'ses_a', 'assistant', 2, 1798000000100, 1798000000900,
			'{"time":{"created":1798000000100,"firstToken":1798000000400,"completed":1798000000900},"agent":"build",
			  "model":{"id":"opus","providerID":"claude-agent","variant":"low"},"content":[],"finish":"tool-calls","cost":0,
			  "tokens":{"input":1000,"output":200,"reasoning":50,"cache":{"read":10000,"write":2000}}}');
		INSERT INTO session_message VALUES ('m3', 'ses_a', 'idle', 3, 1798000001000, 1798000001000, '{}');
		INSERT INTO session_part VALUES ('m2', 'ses_a', 0, 'reasoning', NULL, 1798000000200, 1798000000200,
			'{"type":"reasoning","text":"Need the shell."}');
		INSERT INTO session_part VALUES ('m2', 'ses_a', 1, 'text', NULL, 1798000000300, 1798000000300,
			'{"type":"text","text":"Running it."}');
		INSERT INTO session_part VALUES ('m2', 'ses_a', 2, 'tool', 'call1', 1798000000500, 1798000000700,
			'{"type":"tool","id":"call1","name":"shell","state":{"status":"completed","input":{"command":"hostname"},
			  "content":[{"type":"text","text":"box\n"}]},"time":{"created":1798000000500,"completed":1798000000700}}');

		INSERT INTO session_message VALUES ('m4', 'ses_b', 'assistant', 1, 1798000002100, 1798000002900,
			'{"time":{"created":1798000002100},"model":{"id":"claude-sonnet-4-5","providerID":"anthropic"},"cost":0.5,
			  "tokens":{"input":100,"output":10,"reasoning":0,"cache":{"read":0,"write":0}}}');
		INSERT INTO session_message VALUES ('m5', 'ses_b', 'assistant', 2, 1798000002950, 1798000002950,
			'{"time":{"created":1798000002950},"model":{"id":"mystery-1","providerID":"local"},"cost":0.07,
			  "tokens":{"input":100,"output":10,"reasoning":0,"cache":{"read":0,"write":0}}}');
	`)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOpenCodeModelName(t *testing.T) {
	for _, tc := range []struct {
		in   openCodeModel
		want string
	}{
		{openCodeModel{ID: "opus", ProviderID: "claude-agent"}, "claude-opus-5-5"},
		{openCodeModel{ID: "Sonnet[1m]", ProviderID: "claude-agent"}, "claude-sonnet-5-5"},
		{openCodeModel{ID: "haiku"}, "claude-haiku-5-5"},
		{openCodeModel{ID: "claude-sonnet-4-5", ProviderID: "anthropic"}, "anthropic/claude-sonnet-4-5"},
		{openCodeModel{ID: "anthropic/claude-opus-4-6", ProviderID: "openrouter"}, "anthropic/claude-opus-4-6"},
		{openCodeModel{ID: "qwen4", ProviderID: "deepspace"}, "deepspace/qwen4"},
		{openCodeModel{}, ""},
	} {
		if got := openCodeModelName(tc.in); got != tc.want {
			t.Errorf("openCodeModelName(%+v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseOpenCode(t *testing.T) {
	calc := pricing.NewCalculator()
	reg := NewRegistry(calc)
	b, err := reg.Parse(context.Background(), FileInput{
		FileID: "foc", DeviceID: "dev1", Source: protocol.SourceOpenCode,
		RelPath: "opencode.db.zst", FileKind: protocol.FileKindSQLiteSnapshot, AbsPath: openCodeFixture(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Sessions) != 2 || len(b.Messages) != 4 || len(b.ToolCalls) != 1 || len(b.Usage) != 3 {
		t.Fatalf("sessions=%d messages=%d tools=%d usage=%d", len(b.Sessions), len(b.Messages), len(b.ToolCalls), len(b.Usage))
	}

	a, sub := b.Sessions[0], b.Sessions[1]
	if a.Title != "Run hostname please" || a.ProjectName != "Proj" || a.ProjectPath != "/home/u/proj" || a.Originator != "build" {
		t.Errorf("parent session: %+v", a)
	}
	if a.ModelPrimary != "claude-opus-5-5" || a.APICallCount != 1 || a.MessageCount != 2 || a.ToolCallCount != 1 {
		t.Errorf("parent rollup: %+v", a)
	}
	if a.InputTokens != 1000 || a.CachedInputTokens != 10000 || a.CacheWrite5mTokens != 2000 || a.OutputTokens != 200 || a.ReasoningTokens != 50 {
		t.Errorf("parent tokens: %+v", a)
	}
	if sub.ParentSessionID != a.ID || !sub.IsSidechain || sub.ReportedCostUSD == nil || *sub.ReportedCostUSD != 0.5 {
		t.Errorf("subagent session: %+v", sub)
	}

	// The subscription turn reports $0 but is priced at API-equivalent rates.
	u := b.Usage[0]
	want := calc.EstimateTotalCost("claude-opus-5-5", 1000, 10000, 2000, 0, 200)
	if want <= 0 || math.Abs(u.EstimatedCostUSD-want) > 1e-9 {
		t.Errorf("alias usage cost = %v, want %v", u.EstimatedCostUSD, want)
	}
	if u.Model != "claude-opus-5-5" || u.Effort != "low" || u.TTFTMs != 300 || u.Harness != protocol.SourceOpenCode {
		t.Errorf("alias usage: %+v", u)
	}
	// A priced model uses the rate table, not OpenCode's figure.
	if got, want := b.Usage[1].EstimatedCostUSD, calc.EstimateTotalCost("anthropic/claude-sonnet-4-5", 100, 0, 0, 0, 10); math.Abs(got-want) > 1e-9 || got == 0.5 {
		t.Errorf("priced usage cost = %v, want %v", got, want)
	}
	// A model the rate table cannot price falls back to OpenCode's reported cost.
	if got := b.Usage[2].EstimatedCostUSD; got != 0.07 {
		t.Errorf("unpriced usage cost = %v, want 0.07", got)
	}

	m := b.Messages[1]
	if m.Role != "assistant" || m.ContentText != "Running it." || m.ThinkingText != "Need the shell." || m.StopReason != "tool-calls" || m.DurationMs != 800 {
		t.Errorf("assistant message: %+v", m)
	}
	tc := b.ToolCalls[0]
	if tc.ToolName != "shell" || tc.InputJSON != `{"command":"hostname"}` || tc.OutputText != "box\n" || tc.Status != "completed" || tc.MessageID != m.ID || tc.DurationMs != 200 {
		t.Errorf("tool call: %+v", tc)
	}
}

func TestClaudeSkipsOpenCodeTranscripts(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.jsonl")
	jsonl := `{"type":"user","uuid":"u1","sessionId":"s","entrypoint":"opencode","timestamp":"2026-12-30T22:00:00Z","message":{"role":"user","content":"hi"}}
{"type":"assistant","uuid":"a1","sessionId":"s","entrypoint":"opencode","requestId":"r1","timestamp":"2026-12-30T22:00:01Z","message":{"id":"m1","model":"claude-opus-5-5","role":"assistant","content":[{"type":"text","text":"hello"}],"usage":{"input_tokens":10,"output_tokens":5}}}
`
	if err := os.WriteFile(p, []byte(jsonl), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := NewRegistry(pricing.NewCalculator()).Parse(context.Background(), FileInput{
		FileID: "fc", DeviceID: "dev1", Source: protocol.SourceClaude, RelPath: "projects/x/s.jsonl", AbsPath: p,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Sessions) != 0 || len(b.Usage) != 0 {
		t.Fatalf("OpenCode-run Claude transcript should not be counted: sessions=%d usage=%d", len(b.Sessions), len(b.Usage))
	}
}
