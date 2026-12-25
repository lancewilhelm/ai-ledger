// Package energy estimates the electricity that providers use to serve model requests.
//
// Providers do not publish energy per token, so every result is an order-of-magnitude
// estimate with a low and a high bound. The README lists the sources of the defaults.
package energy

import (
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/lancewilhelm/ai-ledger/internal/protocol"
)

// Class is the rough size of a model, which scales its energy per token.
type Class string

const (
	ClassLarge  Class = "large"
	ClassMedium Class = "medium"
	ClassSmall  Class = "small"
)

// Tokens holds the token counts of one or more requests. Input excludes cached tokens.
type Tokens struct {
	Input, CacheWrite, CachedInput, Output int64
}

// DefaultSettings returns the built-in factors, in Wh per 1,000,000 tokens.
func DefaultSettings() protocol.EnergySettings {
	return protocol.EnergySettings{
		// Epoch AI's typical query for output, and GPU measurements of open models for input.
		Low: protocol.EnergyFactors{InputPerM: 60, CacheWritePerM: 60, CachedInputPerM: 8, OutputPerM: 600},
		// Simon Couch's Claude Code factors, with a measured cost for cached context.
		Central: protocol.EnergyFactors{InputPerM: 390, CacheWritePerM: 490, CachedInputPerM: 8, OutputPerM: 1950},
		// The same factors with cache reads at 10% of fresh input, as API prices suggest.
		High:        protocol.EnergyFactors{InputPerM: 390, CacheWritePerM: 490, CachedInputPerM: 39, OutputPerM: 1950},
		MediumScale: 0.5,
		SmallScale:  0.2,
	}
}

// Classify guesses the size of a model from the words in its name. Unknown models count as large.
func Classify(model string) Class {
	words := strings.FieldsFunc(strings.ToLower(model), func(r rune) bool {
		return !unicode.IsLetter(r)
	})
	class := ClassLarge
	for _, w := range words {
		switch w {
		case "haiku", "luna", "mini", "nano", "flash", "lite":
			return ClassSmall
		case "sonnet", "terra":
			class = ClassMedium
		}
	}
	return class
}

// Estimate returns the estimated energy of tokens that model processed.
func Estimate(s protocol.EnergySettings, model string, t Tokens) protocol.EnergyEstimate {
	scale := 1.0
	switch Classify(model) {
	case ClassMedium:
		scale = s.MediumScale
	case ClassSmall:
		scale = s.SmallScale
	}
	wh := func(f protocol.EnergyFactors) float64 {
		return scale / 1e6 * (float64(t.Input)*f.InputPerM +
			float64(t.CacheWrite)*f.CacheWritePerM +
			float64(t.CachedInput)*f.CachedInputPerM +
			float64(t.Output)*f.OutputPerM)
	}
	return protocol.EnergyEstimate{EnergyWh: wh(s.Central), EnergyLowWh: wh(s.Low), EnergyHighWh: wh(s.High)}
}

// Validate reports the first value that is not usable, or a range whose bounds are out of order.
func Validate(s protocol.EnergySettings) error {
	for _, f := range []struct {
		name              string
		low, central, max float64
	}{
		{"input_per_m", s.Low.InputPerM, s.Central.InputPerM, s.High.InputPerM},
		{"cache_write_per_m", s.Low.CacheWritePerM, s.Central.CacheWritePerM, s.High.CacheWritePerM},
		{"cached_input_per_m", s.Low.CachedInputPerM, s.Central.CachedInputPerM, s.High.CachedInputPerM},
		{"output_per_m", s.Low.OutputPerM, s.Central.OutputPerM, s.High.OutputPerM},
	} {
		if !usable(f.low) || !usable(f.central) || !usable(f.max) {
			return fmt.Errorf("%s must be a non-negative finite number", f.name)
		}
		if f.low > f.central || f.central > f.max {
			return fmt.Errorf("%s must satisfy low <= central <= high", f.name)
		}
	}
	if !usable(s.MediumScale) || !usable(s.SmallScale) {
		return fmt.Errorf("medium_scale and small_scale must be non-negative finite numbers")
	}
	return nil
}

func usable(v float64) bool {
	return v >= 0 && !math.IsNaN(v) && !math.IsInf(v, 0)
}
