package collector

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// installFakeAgy puts an `agy` script on PATH that records each invocation and
// prints a minimal /quota JSON payload.
func installFakeAgy(t *testing.T) (marker string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake agy script requires a POSIX shell")
	}
	binDir := t.TempDir()
	marker = filepath.Join(t.TempDir(), "agy-called")
	script := "#!/bin/sh\n" +
		"echo called >> '" + marker + "'\n" +
		`echo '{"command":{"data":{"groups":[{"buckets":[{"id":"Gemini","remaining_fraction":0.75,"reset_time":"2026-12-01T00:00:00Z"}]}]}}}'` + "\n"
	if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return marker
}

func quotaTestConfig(t *testing.T) Config {
	t.Helper()
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.StatePath = filepath.Join(dir, "collector-state.json")
	cfg.Sources.LimitsPath = filepath.Join(dir, "limits.jsonl")
	cfg.Sources.GeminiDir = filepath.Join(dir, "gemini")
	return cfg
}

func TestPollAgyQuotaIsOffByDefault(t *testing.T) {
	marker := installFakeAgy(t)
	cfg := quotaTestConfig(t)

	if n := PollAgyQuota(context.Background(), cfg); n != 0 {
		t.Fatalf("PollAgyQuota appended %d readings with the default config", n)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("agy was executed with the default config (marker stat err: %v)", err)
	}
	if _, err := os.Stat(cfg.Sources.LimitsPath); !os.IsNotExist(err) {
		t.Fatalf("limits.jsonl was written with the default config (stat err: %v)", err)
	}
}

func TestPollAgyQuotaRunsWhenEnabled(t *testing.T) {
	marker := installFakeAgy(t)
	cfg := quotaTestConfig(t)
	cfg.Sources.EnableAgyQuotaPoll = true

	if n := PollAgyQuota(context.Background(), cfg); n != 1 {
		t.Fatalf("PollAgyQuota appended %d readings, want 1", n)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("agy was not executed when the poll was enabled: %v", err)
	}
}
