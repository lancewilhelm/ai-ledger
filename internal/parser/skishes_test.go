package parser_test

import (
	"context"
	"database/sql"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lancewilhelm/ai-ledger/internal/parser"
	"github.com/lancewilhelm/ai-ledger/internal/pricing"
	"github.com/lancewilhelm/ai-ledger/internal/protocol"
	_ "modernc.org/sqlite"
)

// writeSkishesSnapshot creates a database shaped like the collector's slim Skishes snapshot.
func writeSkishesSnapshot(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "skishes.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
		CREATE TABLE threads (id TEXT PRIMARY KEY, title TEXT NOT NULL, agent_id TEXT NOT NULL, harness TEXT NOT NULL,
			session_id TEXT, status TEXT NOT NULL, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
			model TEXT, effort TEXT, fast INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT 'chat',
			task_id TEXT, person_id TEXT NOT NULL DEFAULT 'default', peer_agent_id TEXT);
		CREATE TABLE messages (id TEXT PRIMARY KEY, thread_id TEXT NOT NULL, role TEXT NOT NULL, text TEXT NOT NULL,
			activities TEXT NOT NULL, status TEXT NOT NULL, error TEXT, created_at INTEGER NOT NULL, completed_at INTEGER,
			harness TEXT, model TEXT, meta TEXT, card TEXT, posted_from TEXT, from_agent_id TEXT);
		CREATE TABLE people (id TEXT, name TEXT, role TEXT);
		CREATE TABLE scheduled_tasks (id TEXT, name TEXT, agent_id TEXT, person_id TEXT);
		CREATE TABLE ledger_agents (person_id TEXT, agent_id TEXT, name TEXT);

		INSERT INTO people VALUES ('default', 'Lance', 'owner'), ('p2', 'Sam', 'member');
		INSERT INTO ledger_agents VALUES ('default', 'cook', 'Chef'), ('p2', 'cook', 'Chef');
		INSERT INTO scheduled_tasks VALUES ('task1', 'Morning brief', 'cook', 'default');

		INSERT INTO threads VALUES ('t1', 'Dinner plans', 'cook', 'claude-subscription', NULL, 'idle',
			1797000000000, 1797000005000, 'claude-sonnet-5-5', 'high', 0, 'schedule', 'task1', 'default', NULL);
		INSERT INTO threads VALUES ('t2', '', 'cook', 'openrouter', NULL, 'idle',
			1797000100000, 1797000100000, NULL, NULL, 0, 'feed', NULL, 'p2', NULL);
		INSERT INTO threads VALUES ('t3', 'Empty', 'cook', 'chatgpt', NULL, 'idle', 1797000200000, 1797000200000, NULL, NULL, 0, 'chat', NULL, 'default', NULL);

		INSERT INTO messages VALUES ('m1', 't1', 'user', 'What is for dinner?', '[]', 'complete', NULL, 1797000000000, 1797000000000,
			NULL, NULL, NULL, NULL, NULL, NULL);
		-- Two model requests: the last one is exact, the first gets the remainder.
		INSERT INTO messages VALUES ('m2', 't1', 'assistant', 'Pasta & salad.', '[
			{"id":"rs_1","kind":"reasoning","title":"Thought it through","detail":"**Checking the pantry**","status":"done","startedAt":1797000001000,"completedAt":1797000002000},
			{"id":"call_1","kind":"command","title":"Ran ls pantry","detail":"$ ls pantry\npasta","status":"done","startedAt":1797000002000,"completedAt":1797000002500},
			{"id":"call_2","kind":"agent","title":"Asked Shopper","status":"failed","startedAt":1797000003000,"delegation":{"targetAgentId":"shop","targetAgentName":"Shopper","prompt":"Any tomatoes?","error":"Shopper is busy"}}
		]', 'complete', NULL, 1797000001000, 1797000005000, 'claude-subscription', 'claude-sonnet-5-5',
			'{"durationMs":4000,"firstTokenMs":900,"effort":"high","fast":false,"resolvedModel":"claude-sonnet-5-5","turns":2,
			  "usage":{"inputTokens":10000,"cachedInputTokens":6000,"cacheCreationTokens":1000,"outputTokens":500,"reasoningTokens":100,"contextWindow":200000},
			  "lastModelRequest":{"usage":{"inputTokens":6000,"cachedInputTokens":4000,"cacheCreationTokens":0,"outputTokens":300,"reasoningTokens":0}}}',
			NULL, NULL, NULL);
		-- A card is a Skishes notice, not a conversation turn.
		INSERT INTO messages VALUES ('m3', 't1', 'card', 'Approve?', '[]', 'complete', NULL, 1797000006000, NULL, NULL, NULL, NULL, '{}', NULL, NULL);

		INSERT INTO messages VALUES ('m4', 't2', 'user', 'Plan a picnic for Saturday', '[]', 'complete', NULL, 1797000100000, NULL, NULL, NULL, NULL, NULL, NULL, NULL);
		INSERT INTO messages VALUES ('m5', 't2', 'assistant', 'Sandwiches.', '[]', 'complete', NULL, 1797000101000, 1797000102000,
			'openrouter', 'acme/picnic-1', '{"resolvedModel":"acme/picnic-1","costUsd":0.25,"usage":{"inputTokens":1000,"outputTokens":200}}', NULL, NULL, NULL);
		-- A posted copy repeats m5 in the feed and must not count its usage again.
		INSERT INTO messages VALUES ('m6', 't2', 'assistant', 'Sandwiches.', '[]', 'complete', NULL, 1797000103000, 1797000103000,
			'openrouter', 'acme/picnic-1', '{"resolvedModel":"acme/picnic-1","costUsd":0.25,"usage":{"inputTokens":1000,"outputTokens":200}}', NULL, 't9', NULL);
		-- A streaming answer has partial usage at most.
		INSERT INTO messages VALUES ('m7', 't2', 'assistant', 'Also…', '[]', 'streaming', NULL, 1797000104000, NULL,
			'openrouter', 'acme/picnic-1', '{"usage":{"inputTokens":50,"outputTokens":5}}', NULL, NULL, NULL);
	`)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParseSkishes(t *testing.T) {
	path := writeSkishesSnapshot(t)
	reg := parser.NewRegistry(pricing.NewCalculator())
	b, err := reg.Parse(context.Background(), parser.FileInput{
		FileID: "fsk", DeviceID: "dev", Source: protocol.SourceSkishes, RelPath: "skishes.db.zst", AbsPath: path,
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(b.Sessions) != 2 {
		t.Fatalf("sessions = %d, want 2 (the empty thread is skipped)", len(b.Sessions))
	}
	s1, s2 := b.Sessions[0], b.Sessions[1]
	if s1.Harness != protocol.SourceSkishes || s1.NativeID != "t1" || s1.Title != "Dinner plans" || s1.ProjectName != "Chef" ||
		s1.Originator != "schedule" || s1.ModelPrimary != "claude-sonnet-5-5" || s1.ProjectPath != "people/default/agents/cook" {
		t.Errorf("unexpected session 1: %+v", s1)
	}
	for _, want := range []string{`"task_name":"Morning brief"`, `"providers":["claude-subscription"]`, `"person_name":"Lance"`} {
		if !strings.Contains(s1.MetadataJSON, want) {
			t.Errorf("session 1 metadata %s lacks %s", s1.MetadataJSON, want)
		}
	}
	if s1.MessageCount != 2 || s1.ToolCallCount != 2 || s1.APICallCount != 2 {
		t.Errorf("session 1 counts: msgs=%d tools=%d api=%d", s1.MessageCount, s1.ToolCallCount, s1.APICallCount)
	}
	// Skishes input 10000 includes 6000 cached and 1000 written, so 3000 are uncached.
	if s1.InputTokens != 3000 || s1.CachedInputTokens != 6000 || s1.CacheWrite5mTokens != 1000 || s1.OutputTokens != 500 || s1.ReasoningTokens != 100 {
		t.Errorf("session 1 tokens: %+v", s1)
	}
	if s1.EndedAt == nil || s1.EndedAt.UnixMilli() != 1797000005000 {
		t.Errorf("session 1 ended at %v", s1.EndedAt)
	}

	// Another person's agent is told apart by name; the title falls back to the first prompt.
	if s2.ProjectName != "Chef (Sam)" || s2.Title != "Plan a picnic for Saturday" || s2.Originator != "feed" {
		t.Errorf("unexpected session 2: %+v", s2)
	}
	if s2.APICallCount != 1 || s2.InputTokens != 1000 || s2.OutputTokens != 200 {
		t.Errorf("session 2 should count only the finished answer: %+v", s2)
	}
	if s2.ReportedCostUSD == nil || *s2.ReportedCostUSD != 0.25 || s2.EstimatedCostUSD != 0.25 {
		t.Errorf("session 2 should use the provider-reported cost: est=%v reported=%v", s2.EstimatedCostUSD, s2.ReportedCostUSD)
	}

	var turn []protocol.UsageEventRecord
	for _, u := range b.Usage {
		if u.SessionID == s1.ID {
			turn = append(turn, u)
		}
	}
	if len(turn) != 2 {
		t.Fatalf("turn usage events = %d, want one per model request", len(turn))
	}
	first, last := turn[0], turn[1]
	if last.InputTokens != 2000 || last.CachedInputTokens != 4000 || last.CacheWrite5mTokens != 0 || last.OutputTokens != 300 {
		t.Errorf("last request should match lastModelRequest: %+v", last)
	}
	if first.InputTokens != 1000 || first.CachedInputTokens != 2000 || first.CacheWrite5mTokens != 1000 || first.OutputTokens != 200 || first.ReasoningTokens != 100 {
		t.Errorf("first request should hold the remainder: %+v", first)
	}
	if first.TTFTMs != 900 || first.Effort != "high" || first.ContextWindow != 200000 || first.RequestID != "m2" || first.RawUsageJSON == "" {
		t.Errorf("first request details: %+v", first)
	}
	var cost float64
	for _, u := range turn {
		cost += u.EstimatedCostUSD
	}
	if cost <= 0 || math.Abs(cost-s1.EstimatedCostUSD) > 1e-12 {
		t.Errorf("turn cost %v vs session cost %v", cost, s1.EstimatedCostUSD)
	}

	var answer *protocol.MessageRecord
	for i := range b.Messages {
		if b.Messages[i].NativeMessageID == "m2" {
			answer = &b.Messages[i]
		}
		if b.Messages[i].NativeMessageID == "m3" {
			t.Error("cards should not become messages")
		}
	}
	if answer == nil || answer.Role != "assistant" || answer.Model != "claude-sonnet-5-5" || answer.ThinkingText != "**Checking the pantry**" ||
		answer.DurationMs != 4000 || answer.Ordinal != 1 || !strings.Contains(answer.MetadataJSON, `"provider":"claude-subscription"`) {
		t.Fatalf("unexpected answer: %+v", answer)
	}

	var cmd, agent *protocol.ToolCallRecord
	for i := range b.ToolCalls {
		switch b.ToolCalls[i].ToolName {
		case "command":
			cmd = &b.ToolCalls[i]
		case "agent":
			agent = &b.ToolCalls[i]
		case "reasoning":
			t.Error("reasoning steps belong in thinking text, not tool calls")
		}
	}
	if cmd == nil || cmd.MessageID != answer.ID || cmd.InputJSON != `{"title":"Ran ls pantry"}` || cmd.OutputText != "$ ls pantry\npasta" || cmd.DurationMs != 500 || cmd.IsError {
		t.Errorf("unexpected command call: %+v", cmd)
	}
	if agent == nil || !agent.IsError || agent.OutputText != "Shopper is busy" || !strings.Contains(agent.InputJSON, `"prompt":"Any tomatoes?"`) {
		t.Errorf("unexpected agent call: %+v", agent)
	}
}

func TestSplitSkishesTurnWithoutLastRequest(t *testing.T) {
	path := writeSkishesSnapshot(t)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// Three requests and no per-request counts: the totals are shared out evenly.
	if _, err := db.Exec(`UPDATE messages SET meta = '{"turns":3,"usage":{"inputTokens":10,"outputTokens":4}}' WHERE id = 'm2'`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	b, err := parser.NewRegistry(pricing.NewCalculator()).Parse(context.Background(), parser.FileInput{
		FileID: "fsk", DeviceID: "dev", Source: protocol.SourceSkishes, RelPath: "skishes.db", AbsPath: path,
	})
	if err != nil {
		t.Fatal(err)
	}
	var in, out []int64
	for _, u := range b.Usage {
		if u.RequestID == "m2" {
			in = append(in, u.InputTokens)
			out = append(out, u.OutputTokens)
			if u.Model != "claude-sonnet-5-5" {
				t.Errorf("model should fall back to the message model, got %q", u.Model)
			}
		}
	}
	if len(in) != 3 || in[0] != 4 || in[1] != 3 || in[2] != 3 || out[0]+out[1]+out[2] != 4 {
		t.Errorf("even split: in=%v out=%v", in, out)
	}
}
