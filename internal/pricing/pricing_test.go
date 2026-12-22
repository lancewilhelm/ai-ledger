package pricing_test

import (
	"math"
	"testing"
	"time"

	"github.com/lancewilhelm/ai-ledger/internal/pricing"
)

func TestPricingSourcePrecedenceAndOverrides(t *testing.T) {
	calc := pricing.NewCalculator()

	// 1. Built-in default lookup with provider prefix + dated suffix
	lk := calc.LookupDetailed("anthropic/claude-opus-4-6-20260201")
	if !lk.Found || lk.Source != pricing.SourceBuiltin || lk.MatchedKey != "claude-opus-4-6" {
		t.Fatalf("unexpected builtin lookup: %+v", lk)
	}

	// 2. Synced T3 rates layer overrides built-in
	t3JSON := `{"document":{"claude-opus-4-6":{"input_cost_per_token":0.000012,"output_cost_per_token":0.000060}}}`
	if n, err := calc.LoadT3RatesBytes([]byte(t3JSON)); err != nil || n != 1 {
		t.Fatalf("LoadT3RatesBytes: n=%d err=%v", n, err)
	}
	lk = calc.LookupDetailed("claude-opus-4-6")
	if lk.Source != pricing.SourceArchivedRates || math.Abs(lk.Rate.PerMillion().Input-12.0) > 1e-6 {
		t.Fatalf("expected archived_rates $12/M, got %+v", lk)
	}

	// 3. Manual override beats synced T3 rates and exposes base fallback
	now := time.Now().UTC()
	calc.SetOverride(pricing.OverrideEntry{
		Model:     "claude-opus-4-6",
		Rate:      pricing.FromPerMillion(5.0, 0.5, 6.25, 10.0, 25.0),
		Notes:     "Custom contract rate",
		UpdatedAt: now,
	})
	if !calc.HasOverride("anthropic/claude-opus-4-6") {
		t.Fatalf("expected HasOverride true for prefixed model")
	}
	lk = calc.LookupDetailed("claude-opus-4-6")
	if lk.Source != pricing.SourceOverride || !lk.BaseFound || lk.BaseSource != pricing.SourceArchivedRates {
		t.Fatalf("expected override with archived_rates base, got %+v", lk)
	}
	if math.Abs(lk.Rate.PerMillion().Input-5.0) > 1e-6 || math.Abs(lk.BaseRate.PerMillion().Input-12.0) > 1e-6 {
		t.Fatalf("unexpected override/base rates: active=%+v base=%+v", lk.Rate.PerMillion(), lk.BaseRate.PerMillion())
	}

	// 4. Zero-cost manual override (e.g. local model) is respected
	calc.SetOverride(pricing.OverrideEntry{
		Model:     "ollama/qwen3",
		Rate:      pricing.FromPerMillion(0, 0, 0, 0, 0),
		Notes:     "Local GPU",
		UpdatedAt: now,
	})
	if cost := calc.EstimateCost("ollama/qwen3", 1_000_000, 0, 0, 0, 500_000); cost != 0 {
		t.Fatalf("expected $0 cost for local override, got %v", cost)
	}

	// 5. Deleting override reverts cleanly to synced T3 rate
	calc.DeleteOverride("claude-opus-4-6")
	lk = calc.LookupDetailed("claude-opus-4-6")
	if lk.Source != pricing.SourceArchivedRates || math.Abs(lk.Rate.PerMillion().Input-12.0) > 1e-6 {
		t.Fatalf("expected revert to archived_rates $12/M, got %+v", lk)
	}
}

func TestPriorityAndLongContextPricing(t *testing.T) {
	calc := pricing.NewCalculator()
	ratesJSON := `{
		"claude-sonnet-5-5": {
			"input_cost_per_token": 0.000003,
			"output_cost_per_token": 0.000015,
			"cache_read_input_token_cost": 0.0000003,
			"cache_creation_input_token_cost": 0.00000375,
			"input_cost_per_token_priority": 0.000006,
			"output_cost_per_token_priority": 0.000030,
			"cache_read_input_token_cost_priority": 0.0000006,
			"input_cost_per_token_above_200k_tokens": 0.000006,
			"output_cost_per_token_above_200k_tokens": 0.0000225,
			"cache_read_input_token_cost_above_200k_tokens": 0.0000006
		}
	}`
	if n, err := calc.LoadT3RatesBytes([]byte(ratesJSON)); err != nil || n != 1 {
		t.Fatalf("LoadT3RatesBytes: n=%d err=%v", n, err)
	}

	// Standard tier under 200k context: 100k input ($0.30) + 10k output ($0.15) = $0.45
	std := calc.EstimateCostWithTier("claude-sonnet-5-5", "standard", 100_000, 0, 0, 0, 10_000)
	if math.Abs(std-0.45) > 1e-6 {
		t.Fatalf("expected standard cost 0.45, got %v", std)
	}

	// Priority tier: 100k input ($0.60) + 10k output ($0.30) = $0.90
	prio := calc.EstimateCostWithTier("claude-sonnet-5-5", "priority", 100_000, 0, 0, 0, 10_000)
	if math.Abs(prio-0.90) > 1e-6 {
		t.Fatalf("expected priority cost 0.90, got %v", prio)
	}

	// Long context (>200k total input): 10k input ($0.06) + 250k cached ($0.15) + 10k output ($0.225) = $0.435
	longCtx := calc.EstimateCostWithTier("claude-sonnet-5-5", "", 10_000, 250_000, 0, 0, 10_000)
	if math.Abs(longCtx-0.435) > 1e-6 {
		t.Fatalf("expected >200k cost 0.435, got %v", longCtx)
	}
}

func TestLongContextThresholdsComeFromTheRateTable(t *testing.T) {
	synced := pricing.NewCalculator()
	if _, err := synced.LoadT3RatesBytes([]byte(`{
		"gpt-6.2-sol": {
			"input_cost_per_token": 0.000002, "output_cost_per_token": 0.00001,
			"cache_read_input_token_cost": 0.0000001, "cache_creation_input_token_cost": 0.0000025,
			"input_cost_per_token_priority": 0.000004, "output_cost_per_token_priority": 0.00002,
			"input_cost_per_token_above_272k_tokens": 0.000004, "output_cost_per_token_above_272k_tokens": 0.000015,
			"cache_read_input_token_cost_above_272k_tokens": 0.0000002,
			"input_cost_per_token_above_272k_tokens_priority": 0.000008,
			"input_cost_per_token_above_272k_tokens_batches": 99
		},
		"claude-haiku-5-5": {
			"input_cost_per_token": 0.0000001, "output_cost_per_token": 0.0000005,
			"cache_creation_input_token_cost_above_1hr": 0.0000002,
			"input_cost_per_token_above_100k_tokens": 0.0000005, "output_cost_per_token_above_100k_tokens": 0.0000025,
			"cache_creation_input_token_cost_above_1hr_above_100k_tokens": 0.000001
		}
	}`)); err != nil {
		t.Fatal(err)
	}
	builtin := pricing.NewCalculator()

	near := func(name string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 1e-9 {
			t.Errorf("%s: got $%v, want $%v", name, got, want)
		}
	}
	for name, calc := range map[string]*pricing.Calculator{"synced": synced, "builtin": builtin} {
		// The threshold counts cached tokens and is exclusive.
		near(name+" sol at 272k", calc.EstimateCost("gpt-6.2-sol", 72_000, 200_000, 0, 0, 10_000), 0.144+0.02+0.1)
		near(name+" sol above 272k", calc.EstimateCost("gpt-6.2-sol", 100_000, 200_000, 0, 0, 10_000), 0.4+0.04+0.15)
		near(name+" haiku at 100k", calc.EstimateCost("claude-haiku-5-5", 100_000, 0, 0, 0, 10_000), 0.01+0.005)
		near(name+" haiku above 100k", calc.EstimateCost("claude-haiku-5-5", 100_000, 0, 0, 100_000, 10_000), 0.05+0.1+0.025)
		// Totals over many requests say nothing about the size of one prompt.
		near(name+" thread total", calc.EstimateTotalCost("gpt-6.2-sol", 1_000_000, 0, 0, 0, 0), 2)
	}
	near("priority above 272k", synced.EstimateCostWithTier("gpt-6.2-sol", "priority", 300_000, 0, 0, 0, 0), 2.4)
}

func TestBuiltinRatesForCurrentModels(t *testing.T) {
	calc := pricing.NewCalculator()
	for model, want := range map[string][3]float64{ // input, cached input, output
		"claude-opus-5-6":   {4, 0.2, 20},
		"claude-sonnet-5-6": {2, 0.1, 10},
		"claude-fable-5-2":  {8, 0.2, 40},
		"claude-haiku-5-5":  {0.1, 0.01, 0.5},
		"gpt-6.3-astra":     {8, 0.4, 40},
		"gpt-6.2-sol":       {2, 0.1, 10},
	} {
		lk := calc.LookupDetailed(model)
		got := lk.Rate.PerMillion()
		if lk.MatchType != "exact" || math.Abs(got.Input-want[0])+math.Abs(got.CachedInput-want[1])+math.Abs(got.Output-want[2]) > 1e-6 {
			t.Errorf("%s: got %s match with %+v, want %v", model, lk.MatchType, got, want)
		}
	}
}
