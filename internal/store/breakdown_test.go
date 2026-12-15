package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/lancewilhelm/ai-ledger/internal/protocol"
)

func TestHarnessBreakdownIncludesSessionsWithoutUsage(t *testing.T) {
	ctx := context.Background()
	st, err := OpenSQLite(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	device, err := st.CreateDevice(ctx, "test-mbp", "", "", "", "device-token-hash")
	if err != nil {
		t.Fatal(err)
	}
	recent := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	older := recent.AddDate(0, -3, 0)
	for _, fixture := range []struct {
		harness string
		started time.Time
		tokens  int64
	}{
		{protocol.SourceVSCodeChat, older, 0},
		{protocol.SourceZed, recent, 50},
		{protocol.SourceCodex, recent, 100},
	} {
		file := protocol.RawFileRecord{DeviceID: device.ID, Source: fixture.harness, RelPath: "chat"}
		if err := st.UpsertRawFile(ctx, &file); err != nil {
			t.Fatal(err)
		}
		bundle := &ParsedFileBundle{Sessions: []protocol.SessionSummary{{
			ID: fixture.harness, NativeID: "chat", DeviceID: device.ID, Harness: fixture.harness,
			SourceFileID: file.ID, StartedAt: fixture.started, InputTokens: fixture.tokens,
		}}}
		if fixture.tokens > 0 {
			bundle.Usage = []protocol.UsageEventRecord{{
				ID: "usage-" + fixture.harness, SessionID: fixture.harness, DeviceID: device.ID,
				Harness: fixture.harness, Timestamp: fixture.started, InputTokens: fixture.tokens,
			}}
		}
		if err := st.ReplaceFileParsedData(ctx, file.ID, bundle); err != nil {
			t.Fatal(err)
		}
	}
	overview, err := st.GetOverview(ctx, QueryFilter{})
	if err != nil {
		t.Fatal(err)
	}
	harnesses := make(map[string]protocol.BreakdownRow)
	for _, row := range overview.ByHarness {
		harnesses[row.Key] = row
	}
	for _, want := range []struct {
		harness       string
		tokens, calls int64
	}{
		{protocol.SourceVSCodeChat, 0, 0},
		{protocol.SourceZed, 50, 0},
		{protocol.SourceCodex, 100, 1},
	} {
		got := harnesses[want.harness]
		if got.SessionCount != 1 || got.TotalTokens != want.tokens || got.APICallCount != want.calls {
			t.Errorf("%s breakdown: got %d sessions, %d tokens, %d calls", want.harness, got.SessionCount, got.TotalTokens, got.APICallCount)
		}
	}
	rows, err := st.GetBreakdown(ctx, QueryFilter{From: &recent}, "harness")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Key == protocol.SourceVSCodeChat {
			t.Error("date filter included an older transcript-only session")
		}
	}
}

func TestRollupsMatchBoundaryAndSubHourQueries(t *testing.T) {
	ctx := context.Background()
	st, err := OpenSQLite(filepath.Join(t.TempDir(), "rollup.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	dev, err := st.CreateDevice(ctx, "dev-1", "", "", "", "tok-1")
	if err != nil {
		t.Fatal(err)
	}
	file := protocol.RawFileRecord{DeviceID: dev.ID, Source: protocol.SourceCodex, RelPath: "s1.jsonl"}
	if err := st.UpsertRawFile(ctx, &file); err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 11, 24, 10, 15, 0, 0, time.UTC)
	t1 := time.Date(2026, 11, 24, 10, 45, 0, 0, time.UTC)
	t2 := time.Date(2026, 11, 24, 11, 15, 0, 0, time.UTC)

	bundle := &ParsedFileBundle{
		Sessions: []protocol.SessionSummary{{
			ID: "s1", NativeID: "s1", DeviceID: dev.ID, Harness: protocol.SourceCodex,
			SourceFileID: file.ID, ProjectName: "ai-ledger", ModelPrimary: "gpt-6.2-sol",
			StartedAt: t0, EndedAt: &t2, MessageCount: 4, ToolCallCount: 3, APICallCount: 2,
			InputTokens: 300, OutputTokens: 100, EstimatedCostUSD: 0.30,
		}},
		Messages: []protocol.MessageRecord{
			{ID: "m1", SessionID: "s1", Ordinal: 1, Role: "user", Timestamp: &t0},
			{ID: "m2", SessionID: "s1", Ordinal: 2, Role: "assistant", Model: "gpt-6.2-sol", Timestamp: &t1},
		},
		ToolCalls: []protocol.ToolCallRecord{
			{ID: "tc1", SessionID: "s1", Ordinal: 1, ToolName: "Bash", Timestamp: &t0},
			{ID: "tc2", SessionID: "s1", Ordinal: 2, ToolName: "Bash", IsError: true, Timestamp: &t1},
			{ID: "tc3", SessionID: "s1", Ordinal: 3, ToolName: "Read", Timestamp: &t2},
		},
		Usage: []protocol.UsageEventRecord{
			{ID: "u1", SessionID: "s1", DeviceID: dev.ID, Harness: protocol.SourceCodex, Model: "gpt-6.2-sol", Effort: "high", Timestamp: t0, InputTokens: 100, OutputTokens: 50, EstimatedCostUSD: 0.10, RawUsageJSON: `{"a":1}`},
			{ID: "u2", SessionID: "s1", DeviceID: dev.ID, Harness: protocol.SourceCodex, Model: "gpt-6.2-sol", Effort: "high", Timestamp: t2, InputTokens: 200, OutputTokens: 50, EstimatedCostUSD: 0.20, RawUsageJSON: `{"b":2}`},
		},
	}
	if err := st.ReplaceFileParsedData(ctx, file.ID, bundle); err != nil {
		t.Fatal(err)
	}

	// Sub-hour boundary filter (10:30..11:30) should fall back to usage_events and exclude u1 (10:15).
	subFrom := time.Date(2026, 11, 24, 10, 30, 0, 0, time.UTC)
	ovSub, err := st.GetOverview(ctx, QueryFilter{From: &subFrom})
	if err != nil {
		t.Fatal(err)
	}
	if ovSub.Totals.InputTokens != 200 || ovSub.Totals.APICallCount != 1 {
		t.Fatalf("sub-hour overview expected 200 input / 1 call, got %+v", ovSub.Totals)
	}

	// Straddling session in ListTopTools (from=10:30) should exclude tc1 (10:15) and keep tc2+tc3.
	toolsSub, err := st.ListTopTools(ctx, QueryFilter{From: &subFrom}, 10)
	if err != nil {
		t.Fatal(err)
	}
	toolMap := map[string]protocol.WrappedToolRow{}
	for _, r := range toolsSub {
		toolMap[r.Tool] = r
	}
	if toolMap["Bash"].Calls != 1 || toolMap["Bash"].Errors != 1 || toolMap["Read"].Calls != 1 {
		t.Fatalf("straddling ListTopTools mismatch: %+v", toolsSub)
	}

	// Precomputed session_turns should contain the 30-minute turn (10:15 -> 10:45).
	turns, err := st.ListSessionTurns(ctx, QueryFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 || turns[0].DurationMs != 30*60*1000 || turns[0].Model != "gpt-6.2-sol" {
		t.Fatalf("unexpected precomputed turns: %+v", turns)
	}

	// RecalculateCosts must keep session_usage_hourly in sync with usage_events.
	if _, _, err := st.RecalculateCosts(ctx, func(_, _, _ string, _, _, _, _, _ int64, cur float64) (float64, bool) {
		return cur * 2, true
	}); err != nil {
		t.Fatal(err)
	}
	ovAfter, err := st.GetOverview(ctx, QueryFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if ovAfter.Totals.EstimatedCostUSD < 0.59 || ovAfter.Totals.EstimatedCostUSD > 0.61 {
		t.Fatalf("expected overview cost ~0.60 after recalculate, got %f", ovAfter.Totals.EstimatedCostUSD)
	}
}

func TestDuplicateIDsAndDuplicateOrdinalsDoNotCorruptRollups(t *testing.T) {
	ctx := context.Background()
	st, err := OpenSQLite(filepath.Join(t.TempDir(), "dups.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	dev, err := st.CreateDevice(ctx, "dev-dup", "", "", "", "tok-dup")
	if err != nil {
		t.Fatal(err)
	}
	file := protocol.RawFileRecord{DeviceID: dev.ID, Source: protocol.SourceCodex, RelPath: "dup.jsonl"}
	if err := st.UpsertRawFile(ctx, &file); err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(30 * time.Second)
	t2 := t0.Add(2 * time.Minute)
	t3 := t2.Add(45 * time.Second)

	// Two turns where both user messages share ordinal 1 and duplicate usage/tool IDs appear in the same bundle.
	bundle := &ParsedFileBundle{
		Sessions: []protocol.SessionSummary{{
			ID: "s-dup", NativeID: "s-dup", DeviceID: dev.ID, Harness: protocol.SourceCodex,
			SourceFileID: file.ID, ModelPrimary: "gpt-6.2-sol", StartedAt: t0, EndedAt: &t3,
		}},
		Messages: []protocol.MessageRecord{
			{ID: "m1", SessionID: "s-dup", Ordinal: 1, Role: "user", Timestamp: &t0},
			{ID: "m2", SessionID: "s-dup", Ordinal: 2, Role: "assistant", Model: "gpt-6.2-sol", Timestamp: &t1},
			{ID: "m3", SessionID: "s-dup", Ordinal: 1, Role: "user", Timestamp: &t2},
			{ID: "m4", SessionID: "s-dup", Ordinal: 3, Role: "assistant", Model: "gpt-6.2-sol", Timestamp: &t3},
		},
		ToolCalls: []protocol.ToolCallRecord{
			{ID: "tc-same", SessionID: "s-dup", Ordinal: 1, ToolName: "Bash", Timestamp: &t0},
			{ID: "tc-same", SessionID: "s-dup", Ordinal: 1, ToolName: "Bash", IsError: true, Timestamp: &t0},
		},
		Usage: []protocol.UsageEventRecord{
			{ID: "u-same", SessionID: "s-dup", DeviceID: dev.ID, Harness: protocol.SourceCodex, Model: "gpt-6.2-sol", Timestamp: t0, InputTokens: 100, EstimatedCostUSD: 0.10},
			{ID: "u-same", SessionID: "s-dup", DeviceID: dev.ID, Harness: protocol.SourceCodex, Model: "gpt-6.2-sol", Timestamp: t0, InputTokens: 250, EstimatedCostUSD: 0.25},
		},
	}
	if err := st.ReplaceFileParsedData(ctx, file.ID, bundle); err != nil {
		t.Fatal(err)
	}

	// Duplicate u-same must keep only the final row (250 tokens, $0.25), not 350 / $0.35.
	ov, err := st.GetOverview(ctx, QueryFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if ov.Totals.InputTokens != 250 || ov.Totals.APICallCount != 1 {
		t.Fatalf("duplicate usage ID drifted rollup: got %+v", ov.Totals)
	}

	// Duplicate tc-same must keep 1 call with 1 error, not 2 calls.
	tools, err := st.ListTopTools(ctx, QueryFilter{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Calls != 1 || tools[0].Errors != 1 {
		t.Fatalf("duplicate tool ID drifted rollup: got %+v", tools)
	}

	// Re-running migration v6 SQL on these duplicate-ordinal messages must produce identical turns.
	v6SQL, err := embeddedMigrationsFS.ReadFile("migrations/0006_fix_session_turns.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, string(v6SQL)); err != nil {
		t.Fatalf("exec v6 sql: %v", err)
	}
	turns, err := st.ListSessionTurns(ctx, QueryFilter{})
	if err != nil {
		t.Fatal(err)
	}
	// Ordered by (ordinal, role, timestamp): (1, user, t0), (1, user, t2), (2, asst, t1 < t2), (3, asst, t3 >= t2) -> 1 valid turn of 45s.
	if len(turns) != 1 || turns[0].DurationMs != 45_000 {
		t.Fatalf("expected 1 turn of 45000ms after v6 rebuild on duplicate ordinals, got %+v", turns)
	}
}
