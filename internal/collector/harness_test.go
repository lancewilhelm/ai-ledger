package collector

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lancewilhelm/ai-ledger/internal/protocol"
)

// fixtureConfig lays out a home directory where Claude Code and Codex have sessions,
// Zed is installed with no threads, and nothing else exists.
func fixtureConfig(t *testing.T) Config {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{
		".claude/projects/p/session.jsonl",
		".claude/history.jsonl",
		".codex/sessions/2026/12/20/rollout.jsonl",
	} {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "zed"), 0o700); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(root, "missing")
	return Config{Sources: SourcesConfig{
		ClaudeDir: filepath.Join(root, ".claude"), CodexDir: filepath.Join(root, ".codex"),
		ZedDataDir: filepath.Join(root, "zed"), ZedConfigDir: missing,
		AntigravityDir: missing, GeminiDir: missing, T3Dir: missing, HermesDir: missing,
		SkishesDir: missing, VSCodeUserDir: missing, CopilotDir: missing, OpenCodeDir: missing,
	}}
}

func discoveredSources(t *testing.T, cfg Config) map[string]int {
	t.Helper()
	files, err := Discover(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, f := range files {
		got[f.Source]++
	}
	return got
}

func TestDisablingHarnessStopsDiscovery(t *testing.T) {
	cfg := fixtureConfig(t)
	if err := SetHarnesses(&cfg.Sources, []string{"Claude"}, false); err != nil {
		t.Fatal(err)
	}
	got := discoveredSources(t, cfg)
	if got[protocol.SourceClaude]+got[protocol.SourceClaudeMeta] != 0 {
		t.Fatalf("claude disabled but discovered %v", got)
	}
	if got[protocol.SourceCodex] != 1 {
		t.Fatalf("codex should still be discovered, got %v", got)
	}
}

func TestSetHarnessesRejectsUnknownWithoutPartialChange(t *testing.T) {
	cfg := fixtureConfig(t)
	err := SetHarnesses(&cfg.Sources, []string{"codex", "cursor"}, false)
	if err == nil || !strings.Contains(err.Error(), "cursor") {
		t.Fatalf("want unknown-harness error, got %v", err)
	}
	if cfg.Sources.DisableCodex {
		t.Fatal("codex was disabled even though the call failed")
	}
	if err := SetHarnesses(&cfg.Sources, []string{"all"}, false); err != nil {
		t.Fatal(err)
	}
	if got := discoveredSources(t, cfg); len(got) != 0 {
		t.Fatalf("all harnesses disabled but discovered %v", got)
	}
}

func TestSurveyCountsDisabledHarnesses(t *testing.T) {
	cfg := fixtureConfig(t)
	cfg.Sources.DisableClaude = true
	statuses, err := SurveyHarnesses(cfg)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]HarnessStatus{}
	for _, st := range statuses {
		byID[st.ID] = st
	}
	if st := byID["claude"]; st.Enabled || st.Files != 2 || !st.Installed {
		t.Fatalf("claude: want disabled with 2 files found, got %+v", st)
	}
	if st := byID["zed"]; !st.Installed || st.Files != 0 {
		t.Fatalf("zed: want installed with no files, got %+v", st)
	}
	if st := byID["hermes"]; st.Installed || st.Files != 0 {
		t.Fatalf("hermes: want not found, got %+v", st)
	}
	if st := byID["opencode"]; st.Installed || st.Files != 0 {
		t.Fatalf("opencode: want not found, got %+v", st)
	}
}

func TestEveryHarnessSourceIsClaimedOnce(t *testing.T) {
	seen := map[string]string{}
	for _, h := range Harnesses {
		var s SourcesConfig
		h.SetEnabled(&s, false)
		if h.Enabled(s) {
			t.Fatalf("%s: SetEnabled(false) did not stick", h.ID)
		}
		for _, src := range h.Sources {
			if prev, dup := seen[src]; dup {
				t.Fatalf("source %q claimed by %s and %s", src, prev, h.ID)
			}
			seen[src] = h.ID
		}
	}
}

func runSetup(t *testing.T, input string) (SourcesConfig, bool, string) {
	t.Helper()
	cfg := fixtureConfig(t)
	statuses, err := SurveyHarnesses(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	saved := RunHarnessSetup(strings.NewReader(input), &out, &cfg.Sources, statuses)
	return cfg.Sources, saved, out.String()
}

func TestHarnessSetupTogglesAndSaves(t *testing.T) {
	s, saved, out := runSetup(t, "2 zed\n\n")
	if !saved {
		t.Fatalf("expected save, output:\n%s", out)
	}
	if !s.DisableClaude || !s.DisableZed || s.DisableCodex {
		t.Fatalf("want claude and zed off, codex on; got %+v", s)
	}
}

func TestHarnessSetupFoundKeepsOnlyInstalled(t *testing.T) {
	s, saved, _ := runSetup(t, "found\n\n")
	if !saved {
		t.Fatal("expected save")
	}
	for _, h := range Harnesses {
		want := h.ID == "claude" || h.ID == "codex" || h.ID == "zed"
		if h.Enabled(s) != want {
			t.Fatalf("%s enabled=%v, want %v", h.ID, h.Enabled(s), want)
		}
	}
}

func TestHarnessSetupQuitOrEOFLeavesConfig(t *testing.T) {
	for _, input := range []string{"none\nq\n", "none\n"} {
		s, saved, _ := runSetup(t, input)
		if saved || s.DisableClaude || s.DisableCodex {
			t.Fatalf("input %q: want no change, got saved=%v %+v", input, saved, s)
		}
	}
}

func TestHarnessSetupReportsBadTokens(t *testing.T) {
	_, _, out := runSetup(t, "42 cursor\n\n")
	if !strings.Contains(out, `Skipped "42"`) || !strings.Contains(out, `Skipped "cursor"`) {
		t.Fatalf("expected skipped-token messages, got:\n%s", out)
	}
}
