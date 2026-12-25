package energy

import (
	"math"
	"testing"
)

func TestClassify(t *testing.T) {
	for model, want := range map[string]Class{
		"claude-opus-5-6":       ClassLarge,
		"claude-sonnet-5-5":     ClassMedium,
		"claude-haiku-5-5":      ClassSmall,
		"gpt-6.1-terra":         ClassMedium,
		"gpt-6-luna":            ClassSmall,
		"openai/gpt-5-mini":     ClassSmall,
		"gemini-4-neon-high":    ClassLarge, // "gemini" contains "mini"
		"gemini-2.5-flash-lite": ClassSmall,
		"":                      ClassLarge,
	} {
		if got := Classify(model); got != want {
			t.Errorf("Classify(%q) = %s, want %s", model, got, want)
		}
	}
}

func TestEstimate(t *testing.T) {
	s := DefaultSettings()
	tokens := Tokens{Input: 1e6, CacheWrite: 1e6, CachedInput: 10e6, Output: 1e6}
	large := Estimate(s, "claude-opus-5-6", tokens)
	if large.EnergyLowWh != 800 || large.EnergyWh != 2910 || large.EnergyHighWh != 3220 {
		t.Fatalf("large = %+v", large)
	}
	if small := Estimate(s, "claude-haiku-5-5", tokens); math.Abs(small.EnergyWh-582) > 1e-9 {
		t.Fatalf("small = %+v", small)
	}
}

func TestValidate(t *testing.T) {
	if err := Validate(DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	s := DefaultSettings()
	s.Low.OutputPerM = s.Central.OutputPerM + 1
	if Validate(s) == nil {
		t.Error("expected an error when low > central")
	}
	s = DefaultSettings()
	s.SmallScale = -1
	if Validate(s) == nil {
		t.Error("expected an error for a negative scale")
	}
}
