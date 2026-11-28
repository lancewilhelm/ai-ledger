package analytics_test

import (
	"math"
	"testing"
	"time"

	"github.com/lancewilhelm/ai-ledger/internal/analytics"
	"github.com/lancewilhelm/ai-ledger/internal/protocol"
	"github.com/lancewilhelm/ai-ledger/internal/store"
)

func TestIsotonicL1SmoothsOutliers(t *testing.T) {
	// Stale reading (2) sandwiched between 10 and 12 should be smoothed up.
	in := []float64{5, 10, 2, 12, 15}
	fit := analytics.IsotonicL1(in)
	if len(fit) != len(in) {
		t.Fatalf("unexpected length: %d", len(fit))
	}
	for i := 1; i < len(fit); i++ {
		if fit[i] < fit[i-1] {
			t.Fatalf("expected non-decreasing fit, got %v", fit)
		}
	}
}

func TestEstimateLimitValues(t *testing.T) {
	base := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	reset := base.Add(5 * time.Hour)

	// Simulate 6 crossings of 1% each with $2.00 of matched Codex API cost per 1%.
	var readings []protocol.LimitReadingRecord
	var usage []store.AnalyticsUsageRow
	for i := 0; i <= 6; i++ {
		ts := base.Add(time.Duration(i*5) * time.Minute)
		readings = append(readings, protocol.LimitReadingRecord{
			ID:          "r",
			DeviceID:    "dev1",
			SessionID:   "s1",
			Timestamp:   ts,
			Provider:    "codex",
			LimitID:     "codex",
			WindowName:  "codex:300m",
			UsedPercent: float64(10 + i),
			ResetsAt:    &reset,
			PlanType:    "pro",
			Source:      "codex-rollout",
		})
		if i > 0 && i < 6 {
			usage = append(usage, store.AnalyticsUsageRow{
				ID:               "u",
				SessionID:        "s1",
				DeviceID:         "dev1",
				Harness:          "codex",
				Model:            "gpt-6.2-sol",
				Timestamp:        ts.Add(2 * time.Minute),
				InputTokens:      10000,
				OutputTokens:     2000,
				EstimatedCostUSD: 2.0,
			})
		}
	}

	res := analytics.EstimateLimitValues(readings, usage)
	if len(res.Rows) != 1 {
		t.Fatalf("expected 1 limit value row, got %+v", res)
	}
	row := res.Rows[0]
	if row.USDPerPct == nil || math.Abs(*row.USDPerPct-2.0) > 0.05 {
		t.Fatalf("expected ~$2.00 per 1%%, got %+v", row)
	}
	if row.FullWindowUSD == nil || math.Abs(*row.FullWindowUSD-200) > 5 {
		t.Fatalf("expected ~$200 full window, got %+v", row)
	}
}

func TestBuildWrappedConcurrencyAndTurns(t *testing.T) {
	t0 := time.Date(2026, 11, 25, 14, 0, 0, 0, time.UTC)
	usage := []store.AnalyticsUsageRow{
		{ID: "1", SessionID: "s1", DeviceID: "d1", Harness: "claude", Model: "claude-opus-5-5", Effort: "high", Timestamp: t0, InputTokens: 1000, CachedInputTokens: 9000, OutputTokens: 500, EstimatedCostUSD: 0.15, WaitMs: 4200},
		{ID: "2", SessionID: "s2", DeviceID: "d1", Harness: "codex", Model: "gpt-6.2-sol", Effort: "medium", Timestamp: t0, InputTokens: 2000, CachedInputTokens: 8000, OutputTokens: 800, EstimatedCostUSD: 0.25, WaitMs: 6500},
		{ID: "3", SessionID: "s1", DeviceID: "d1", Harness: "claude", Model: "claude-sonnet-5-5", Effort: "high", Timestamp: t0.Add(12 * time.Minute), InputTokens: 1000, CachedInputTokens: 9000, OutputTokens: 400, EstimatedCostUSD: 0.05, WaitMs: 2100},
		{ID: "4", SessionID: "s2", DeviceID: "d1", Harness: "codex", Model: "gpt-6.2-sol", Effort: "medium", Timestamp: t0.Add(12 * time.Minute), InputTokens: 1000, CachedInputTokens: 8000, OutputTokens: 400, EstimatedCostUSD: 0.10, WaitMs: 3100},
		{ID: "5", SessionID: "s1", DeviceID: "d1", Harness: "claude", Model: "claude-sonnet-5-5", Effort: "high", Timestamp: t0.Add(25 * time.Minute), InputTokens: 1000, CachedInputTokens: 9000, OutputTokens: 400, EstimatedCostUSD: 0.05, WaitMs: 2100},
		{ID: "6", SessionID: "s2", DeviceID: "d1", Harness: "codex", Model: "gpt-6.2-sol", Effort: "medium", Timestamp: t0.Add(25 * time.Minute), InputTokens: 1000, CachedInputTokens: 8000, OutputTokens: 400, EstimatedCostUSD: 0.10, WaitMs: 3100},
	}
	turns := []store.AnalyticsTurnInput{
		{SessionID: "s1", Role: "user", Timestamp: t0.Add(-10 * time.Second)},
		{SessionID: "s1", Role: "assistant", Model: "claude-opus-5-5", Timestamp: t0.Add(2 * time.Minute)},
	}
	w := analytics.BuildWrapped(
		usage,
		store.AnalyticsAllTime{First: &t0, Last: &t0, Events: 6, Sessions: 2, Tokens: 50900, Cost: 0.70},
		[]protocol.WrappedToolRow{{Tool: "Bash", Calls: 12, Errors: 1}},
		turns,
		nil,
		nil,
		analytics.WrappedOptions{TZOffsetMin: 0},
	)
	if w.Events != 6 || w.Sessions != 2 || w.ModelSwitches != 1 {
		t.Fatalf("unexpected wrapped totals: events=%d sessions=%d switches=%d", w.Events, w.Sessions, w.ModelSwitches)
	}
	if w.Peak.Agents < 2 {
		t.Fatalf("expected peak >= 2 concurrent agents, got %+v", w.Peak)
	}
	if w.Turns == nil || w.Turns.N != 1 {
		t.Fatalf("expected 1 turn in summary, got %+v", w.Turns)
	}
	if w.ActiveDays != 1 || w.LongestStreak != 1 {
		t.Fatalf("expected 1 active day and 1 streak, got %d / %d", w.ActiveDays, w.LongestStreak)
	}
}
