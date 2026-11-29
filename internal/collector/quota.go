package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// CreateClaudeConfigQuotaSnapshot extracts only cachedUsageUtilization and safe
// plan-tier metadata from ~/.claude.json into a temporary JSON file so OAuth
// tokens or other config keys never leave the device.
// Caller is responsible for removing filepath.Dir(returnedPath).
func CreateClaudeConfigQuotaSnapshot(srcPath string) (string, error) {
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		return "", err
	}
	var doc struct {
		CachedUsageUtilization json.RawMessage `json:"cachedUsageUtilization"`
		OAuthAccount           *struct {
			PlanDisplayName           string `json:"planDisplayName,omitempty"`
			OrganizationRateLimitTier string `json:"organizationRateLimitTier,omitempty"`
			UserRateLimitTier         string `json:"userRateLimitTier,omitempty"`
		} `json:"oauthAccount"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", err
	}
	if len(doc.CachedUsageUtilization) == 0 || string(doc.CachedUsageUtilization) == "null" {
		return "", fmt.Errorf("no cachedUsageUtilization present")
	}

	slim := map[string]any{
		"cachedUsageUtilization": json.RawMessage(doc.CachedUsageUtilization),
	}
	if doc.OAuthAccount != nil {
		slim["oauthAccount"] = doc.OAuthAccount
	}
	outBytes, err := json.Marshal(slim)
	if err != nil {
		return "", err
	}

	tmpDir, err := os.MkdirTemp("", "ai-ledger-claude-quota-*")
	if err != nil {
		return "", err
	}
	dstPath := filepath.Join(tmpDir, "claude-quota.json")
	if err := os.WriteFile(dstPath, outBytes, 0o600); err != nil {
		os.RemoveAll(tmpDir)
		return "", err
	}
	return dstPath, nil
}

type quotaReadingLine struct {
	TS          string  `json:"ts"`
	Provider    string  `json:"provider"`
	LimitID     string  `json:"limit_id,omitempty"`
	Window      string  `json:"window"`
	UsedPercent float64 `json:"used_percent"`
	ResetsAt    string  `json:"resets_at,omitempty"`
	Plan        string  `json:"plan,omitempty"`
	Source      string  `json:"source"`
}

type quotaPollState struct {
	LastPolled map[string]int64            `json:"last_polled,omitempty"`
	LastDirMod map[string]int64            `json:"last_dir_mod,omitempty"`
	LastValues map[string]quotaReadingLine `json:"last_values,omitempty"`
}

func quotaStatePath(cfg Config) string {
	return filepath.Join(filepath.Dir(cfg.StatePath), "quota-poll-state.json")
}

func loadQuotaPollState(path string) quotaPollState {
	st := quotaPollState{
		LastPolled: make(map[string]int64),
		LastDirMod: make(map[string]int64),
		LastValues: make(map[string]quotaReadingLine),
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return st
	}
	_ = json.Unmarshal(raw, &st)
	if st.LastPolled == nil {
		st.LastPolled = make(map[string]int64)
	}
	if st.LastDirMod == nil {
		st.LastDirMod = make(map[string]int64)
	}
	if st.LastValues == nil {
		st.LastValues = make(map[string]quotaReadingLine)
	}
	return st
}

func saveQuotaPollState(path string, st quotaPollState) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, append(raw, '\n'), 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
}

func appendChangedLimitReadings(cfg Config, st *quotaPollState, readings []quotaReadingLine) int {
	if len(readings) == 0 || cfg.Sources.LimitsPath == "" {
		return 0
	}
	var changed []quotaReadingLine
	for _, r := range readings {
		key := r.Provider + "|" + r.Window
		prev, ok := st.LastValues[key]
		if !ok || prev.UsedPercent != r.UsedPercent || prev.ResetsAt != r.ResetsAt || prev.Plan != r.Plan {
			changed = append(changed, r)
			st.LastValues[key] = r
		}
	}
	if len(changed) == 0 {
		return 0
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Sources.LimitsPath), 0o700); err != nil {
		return 0
	}
	f, err := os.OpenFile(cfg.Sources.LimitsPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0
	}
	defer f.Close()
	for _, r := range changed {
		if b, err := json.Marshal(r); err == nil {
			_, _ = f.Write(append(b, '\n'))
		}
	}
	return len(changed)
}

// PollAgyQuota checks `agy -p /quota --output-format json` at most every 15 minutes
// when Antigravity conversation directories have changed (or every 6 hours), and appends
// any changed quota readings to the collector's limits.jsonl file.
//
// It does nothing unless sources.enable_agy_quota_poll is set, because automated
// quota checks have been reported to get Antigravity accounts banned.
func PollAgyQuota(ctx context.Context, cfg Config) int {
	if !cfg.Sources.EnableAgyQuotaPoll || cfg.Sources.LimitsPath == "" {
		return 0
	}
	agyBin, err := exec.LookPath("agy")
	if err != nil {
		return 0
	}

	stPath := quotaStatePath(cfg)
	st := loadQuotaPollState(stPath)
	now := time.Now().Unix()
	last := st.LastPolled["antigravity"]
	if now-last < 15*60 {
		return 0
	}

	// Check whether conversation directories changed since last poll (unless 6h passed)
	var maxMod int64
	if cfg.Sources.GeminiDir != "" {
		for _, sub := range []string{"antigravity/conversations", "antigravity-cli/conversations"} {
			p := filepath.Join(cfg.Sources.GeminiDir, sub)
			if info, err := os.Stat(p); err == nil && info.ModTime().Unix() > maxMod {
				maxMod = info.ModTime().Unix()
			}
		}
	}
	if last > 0 && now-last < 6*3600 && maxMod <= st.LastDirMod["antigravity"] {
		return 0
	}

	pctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	tmpDir, err := os.MkdirTemp("", "ai-ledger-agy-quota-*")
	if err != nil {
		return 0
	}
	defer os.RemoveAll(tmpDir)

	cmd := exec.CommandContext(pctx, agyBin, "-p", "/quota", "--output-format", "json")
	cmd.Dir = tmpDir
	out, err := cmd.Output()
	st.LastPolled["antigravity"] = now
	if maxMod > 0 {
		st.LastDirMod["antigravity"] = maxMod
	}
	if err != nil {
		saveQuotaPollState(stPath, st)
		return 0
	}

	var parsed struct {
		Command struct {
			Data struct {
				Groups []struct {
					Buckets []struct {
						ID                string   `json:"id"`
						RemainingFraction *float64 `json:"remaining_fraction"`
						ResetTime         string   `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), &parsed); err != nil {
		saveQuotaPollState(stPath, st)
		return 0
	}

	tsStr := time.Now().UTC().Format(time.RFC3339)
	var readings []quotaReadingLine
	for _, g := range parsed.Command.Data.Groups {
		for _, b := range g.Buckets {
			if b.ID == "" || b.RemainingFraction == nil {
				continue
			}
			used := (1.0 - *b.RemainingFraction) * 100.0
			if used < 0 {
				used = 0
			}
			if used > 100 {
				used = 100
			}
			readings = append(readings, quotaReadingLine{
				TS:          tsStr,
				Provider:    "antigravity",
				LimitID:     strings.ToLower(b.ID),
				Window:      strings.ToLower(b.ID),
				UsedPercent: used,
				ResetsAt:    b.ResetTime,
				Source:      "tracker",
			})
		}
	}
	n := appendChangedLimitReadings(cfg, &st, readings)
	saveQuotaPollState(stPath, st)
	return n
}

type statuslineHookConfig struct {
	SettingsPath string          `json:"settings_path"`
	Previous     json.RawMessage `json:"previous,omitempty"`
}

func statuslineMetaPath(cfg Config) string {
	return filepath.Join(filepath.Dir(cfg.StatePath), "claude-statusline.json")
}

// RunClaudeStatusline reads Claude Code's statusline JSON payload from stdin,
// appends changed five_hour/seven_day rate-limit readings to limits.jsonl, and
// forwards the original stdin to the user's previous statusLine command if any.
func RunClaudeStatusline(cfg Config, stdin io.Reader, stdout io.Writer) int {
	raw, _ := io.ReadAll(stdin)
	var payload struct {
		RateLimits *struct {
			FiveHour *struct {
				UsedPercentage *float64 `json:"used_percentage"`
				ResetsAt       any      `json:"resets_at"`
			} `json:"five_hour"`
			SevenDay *struct {
				UsedPercentage *float64 `json:"used_percentage"`
				ResetsAt       any      `json:"resets_at"`
			} `json:"seven_day"`
		} `json:"rate_limits"`
	}
	if json.Unmarshal(raw, &payload) == nil && payload.RateLimits != nil {
		tsStr := time.Now().UTC().Format(time.RFC3339)
		var readings []quotaReadingLine
		if payload.RateLimits.FiveHour != nil && payload.RateLimits.FiveHour.UsedPercentage != nil {
			readings = append(readings, quotaReadingLine{
				TS:          tsStr,
				Provider:    "claude",
				LimitID:     "claude",
				Window:      "five_hour",
				UsedPercent: *payload.RateLimits.FiveHour.UsedPercentage,
				ResetsAt:    formatAnyResetsAt(payload.RateLimits.FiveHour.ResetsAt),
				Source:      "tracker",
			})
		}
		if payload.RateLimits.SevenDay != nil && payload.RateLimits.SevenDay.UsedPercentage != nil {
			readings = append(readings, quotaReadingLine{
				TS:          tsStr,
				Provider:    "claude",
				LimitID:     "claude",
				Window:      "seven_day",
				UsedPercent: *payload.RateLimits.SevenDay.UsedPercentage,
				ResetsAt:    formatAnyResetsAt(payload.RateLimits.SevenDay.ResetsAt),
				Source:      "tracker",
			})
		}
		if len(readings) > 0 {
			stPath := quotaStatePath(cfg)
			st := loadQuotaPollState(stPath)
			appendChangedLimitReadings(cfg, &st, readings)
			saveQuotaPollState(stPath, st)
		}
	}

	// Forward to the user's previous statusLine command, if saved.
	metaBytes, err := os.ReadFile(statuslineMetaPath(cfg))
	if err != nil {
		return 0
	}
	var meta statuslineHookConfig
	if json.Unmarshal(metaBytes, &meta) != nil || len(meta.Previous) == 0 {
		return 0
	}
	var prev struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(meta.Previous, &prev) != nil || strings.TrimSpace(prev.Command) == "" {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", prev.Command)
	cmd.Stdin = bytes.NewReader(raw)
	cmd.Stdout = stdout
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		return 1
	}
	return 0
}

// InstallClaudeStatusline wraps statusLine in ~/.claude/settings.json to call
// `ai-ledger-collector statusline`, saving any previous command so it continues running.
func InstallClaudeStatusline(cfg Config, cfgPath string) (string, error) {
	settingsPath := filepath.Join(cfg.Sources.ClaudeDir, "settings.json")
	settings := make(map[string]any)
	if raw, err := os.ReadFile(settingsPath); err == nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &settings); err != nil {
			return "", fmt.Errorf("parse %s: %w", settingsPath, err)
		}
	}

	exe, err := os.Executable()
	if err != nil {
		exe = "ai-ledger-collector"
	}
	hookCmd := fmt.Sprintf("%q statusline --config %q", exe, cfgPath)

	curRaw, hasCur := settings["statusLine"]
	alreadyOurs := false
	if m, ok := curRaw.(map[string]any); ok {
		if c, ok := m["command"].(string); ok && strings.Contains(c, "ai-ledger-collector") && strings.Contains(c, "statusline") {
			alreadyOurs = true
		}
	}
	if !alreadyOurs {
		meta := statuslineHookConfig{SettingsPath: settingsPath}
		if hasCur && curRaw != nil {
			if b, err := json.Marshal(curRaw); err == nil {
				meta.Previous = b
			}
		}
		if err := os.MkdirAll(filepath.Dir(statuslineMetaPath(cfg)), 0o700); err != nil {
			return "", err
		}
		mb, _ := json.MarshalIndent(meta, "", "  ")
		if err := os.WriteFile(statuslineMetaPath(cfg), append(mb, '\n'), 0o600); err != nil {
			return "", err
		}
	}

	settings["statusLine"] = map[string]any{
		"type":    "command",
		"command": hookCmd,
	}
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		return "", err
	}
	out, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return "", err
	}
	tmp := settingsPath + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, settingsPath); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return settingsPath, nil
}

// UninstallClaudeStatusline restores the previous statusLine in ~/.claude/settings.json.
func UninstallClaudeStatusline(cfg Config) (string, error) {
	metaBytes, err := os.ReadFile(statuslineMetaPath(cfg))
	if err != nil {
		return "", fmt.Errorf("statusline hook is not installed (%w)", err)
	}
	var meta statuslineHookConfig
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return "", err
	}
	settingsPath := meta.SettingsPath
	if settingsPath == "" {
		settingsPath = filepath.Join(cfg.Sources.ClaudeDir, "settings.json")
	}
	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		return "", err
	}
	settings := make(map[string]any)
	if err := json.Unmarshal(raw, &settings); err != nil {
		return "", err
	}
	if len(meta.Previous) > 0 && string(meta.Previous) != "null" {
		var prev any
		if json.Unmarshal(meta.Previous, &prev) == nil {
			settings["statusLine"] = prev
		}
	} else {
		delete(settings, "statusLine")
	}
	out, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return "", err
	}
	tmp := settingsPath + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, settingsPath); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	_ = os.Remove(statuslineMetaPath(cfg))
	return settingsPath, nil
}

func formatAnyResetsAt(v any) string {
	switch x := v.(type) {
	case float64:
		if x <= 0 {
			return ""
		}
		if x > 1e14 {
			x /= 1e6
		} else if x > 1e11 {
			x /= 1e3
		}
		return time.Unix(int64(x), 0).UTC().Format(time.RFC3339)
	case string:
		return strings.TrimSpace(x)
	}
	return ""
}
