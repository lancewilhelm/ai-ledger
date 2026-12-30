package collector

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/lancewilhelm/ai-ledger/internal/protocol"
)

// Harness is one AI tool whose local logs the collector can harvest. Each harness
// maps onto an existing disable_* flag in SourcesConfig, so configs written before
// the registry existed keep working unchanged.
type Harness struct {
	ID      string   // name used on the command line, e.g. "claude"
	Label   string   // display name, e.g. "Claude Code"
	Sources []string // protocol source names that Discover emits for this harness
	paths   func(SourcesConfig) []string
	off     func(*SourcesConfig) *bool
}

// Harnesses lists every built-in harness in display order.
var Harnesses = []Harness{
	{
		ID: "codex", Label: "Codex",
		Sources: []string{protocol.SourceCodex, protocol.SourceCodexMeta},
		paths:   func(s SourcesConfig) []string { return []string{s.CodexDir} },
		off:     func(s *SourcesConfig) *bool { return &s.DisableCodex },
	},
	{
		ID: "claude", Label: "Claude Code",
		Sources: []string{protocol.SourceClaude, protocol.SourceClaudeMeta, protocol.SourceClaudeConfig},
		paths:   func(s SourcesConfig) []string { return []string{s.ClaudeDir} },
		off:     func(s *SourcesConfig) *bool { return &s.DisableClaude },
	},
	{
		ID: "antigravity", Label: "Antigravity",
		Sources: []string{protocol.SourceAntigravity, protocol.SourceAntigravityDB, protocol.SourceAntigravityLog},
		paths: func(s SourcesConfig) []string {
			return []string{
				s.AntigravityDir,
				joinIfSet(s.GeminiDir, "antigravity"),
				joinIfSet(s.GeminiDir, "antigravity-cli"),
			}
		},
		off: func(s *SourcesConfig) *bool { return &s.DisableAG },
	},
	{
		ID: "t3", Label: "T3 Code",
		Sources: []string{protocol.SourceT3, protocol.SourceRates},
		paths:   func(s SourcesConfig) []string { return []string{s.T3Dir} },
		off:     func(s *SourcesConfig) *bool { return &s.DisableT3 },
	},
	{
		ID: "hermes", Label: "Hermes",
		Sources: []string{protocol.SourceHermes},
		paths:   func(s SourcesConfig) []string { return []string{s.HermesDir} },
		off:     func(s *SourcesConfig) *bool { return &s.DisableHermes },
	},
	{
		ID: "skishes", Label: "Skishes",
		Sources: []string{protocol.SourceSkishes},
		paths:   func(s SourcesConfig) []string { return []string{s.SkishesDir} },
		off:     func(s *SourcesConfig) *bool { return &s.DisableSkishes },
	},
	{
		ID: "opencode", Label: "OpenCode",
		Sources: []string{protocol.SourceOpenCode},
		paths:   func(s SourcesConfig) []string { return []string{s.OpenCodeDir} },
		off:     func(s *SourcesConfig) *bool { return &s.DisableOpenCode },
	},
	{
		ID: "zed", Label: "Zed",
		Sources: []string{protocol.SourceZed},
		paths:   func(s SourcesConfig) []string { return []string{s.ZedDataDir, s.ZedConfigDir} },
		off:     func(s *SourcesConfig) *bool { return &s.DisableZed },
	},
	{
		ID: "vscode", Label: "VS Code Chat",
		Sources: []string{protocol.SourceVSCodeChat},
		paths:   func(s SourcesConfig) []string { return []string{s.VSCodeUserDir} },
		off:     func(s *SourcesConfig) *bool { return &s.DisableVSCode },
	},
	{
		ID: "copilot", Label: "Copilot CLI",
		Sources: []string{protocol.SourceCopilotCLI},
		paths:   func(s SourcesConfig) []string { return []string{s.CopilotDir} },
		off:     func(s *SourcesConfig) *bool { return &s.DisableCopilot },
	},
}

// Enabled reports whether the collector harvests this harness.
func (h Harness) Enabled(s SourcesConfig) bool { return !*h.off(&s) }

// SetEnabled turns harvesting of this harness on or off.
func (h Harness) SetEnabled(s *SourcesConfig, on bool) { *h.off(s) = !on }

// Installed reports whether any of the harness's data directories exist on this machine.
func (h Harness) Installed(s SourcesConfig) bool {
	for _, p := range h.paths(s) {
		if dirExists(p) {
			return true
		}
	}
	return false
}

// FindHarness looks up a harness by its ID, ignoring case.
func FindHarness(id string) (Harness, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, h := range Harnesses {
		if h.ID == id {
			return h, true
		}
	}
	return Harness{}, false
}

// HarnessIDs returns every harness ID in display order.
func HarnessIDs() []string {
	ids := make([]string, len(Harnesses))
	for i, h := range Harnesses {
		ids[i] = h.ID
	}
	return ids
}

// SetHarnesses turns the named harnesses on or off. The ID "all" selects every harness.
// It validates every ID before it changes anything.
func SetHarnesses(s *SourcesConfig, ids []string, on bool) error {
	var picked []Harness
	for _, id := range ids {
		if strings.EqualFold(strings.TrimSpace(id), "all") {
			picked = append(picked, Harnesses...)
			continue
		}
		h, ok := FindHarness(id)
		if !ok {
			return fmt.Errorf("unknown harness %q (known: %s, all)", id, strings.Join(HarnessIDs(), ", "))
		}
		picked = append(picked, h)
	}
	for _, h := range picked {
		h.SetEnabled(s, on)
	}
	return nil
}

// HarnessStatus is what the collector knows about one harness on this machine.
type HarnessStatus struct {
	Harness
	Enabled   bool
	Installed bool
	Files     int
	Bytes     int64
}

// SurveyHarnesses reports, for every harness, whether it is enabled and installed and
// how many files it would sync. It discovers files as if every harness were enabled,
// so a disabled harness still shows what turning it on would collect.
func SurveyHarnesses(cfg Config) ([]HarnessStatus, error) {
	all := cfg
	for _, h := range Harnesses {
		h.SetEnabled(&all.Sources, true)
	}
	files, err := Discover(all)
	if err != nil {
		return nil, err
	}
	bySource := make(map[string]int, len(Harnesses))
	for i, h := range Harnesses {
		for _, src := range h.Sources {
			bySource[src] = i
		}
	}
	out := make([]HarnessStatus, len(Harnesses))
	for i, h := range Harnesses {
		out[i] = HarnessStatus{
			Harness:   h,
			Enabled:   h.Enabled(cfg.Sources),
			Installed: h.Installed(cfg.Sources),
		}
	}
	for _, f := range files {
		if i, ok := bySource[f.Source]; ok {
			out[i].Files++
			out[i].Bytes += f.Size
		}
	}
	return out, nil
}

func joinIfSet(dir, sub string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, sub)
}
