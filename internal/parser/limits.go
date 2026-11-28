package parser

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/lancewilhelm/ai-ledger/internal/protocol"
	"github.com/lancewilhelm/ai-ledger/internal/store"
)

const (
	minValidWaitMs = 200
	maxValidWaitMs = 30 * 60 * 1000
)

func clampWaitMs(ms int64) int64 {
	if ms < minValidWaitMs || ms > maxValidWaitMs {
		return 0
	}
	return ms
}

var (
	claudeMaxTierRE = regexp.MustCompile(`max_(5|20)x`)
	agyLogLineRE    = regexp.MustCompile(`^[EWI](\d\d)(\d\d) (\d\d):(\d\d):(\d\d)`)
	agyFileDateRE   = regexp.MustCompile(`(\d{4})(\d\d)(\d\d)_\d{6}`)
	agyResetDurRE   = regexp.MustCompile(`(?i)resets?\s+in\s+([0-9hms\s]+)`)
	durPartRE       = regexp.MustCompile(`(\d+)\s*([hms])`)
)

func claudePlanFromAccount(planDisplay, orgTier, userTier string) string {
	name := strings.ToLower(strings.TrimSpace(planDisplay))
	tier := strings.ToLower(strings.TrimSpace(orgTier + " " + userTier))
	if name != "" && name != "max" && name != "other" {
		return name
	}
	if m := claudeMaxTierRE.FindStringSubmatch(tier); len(m) == 2 {
		return "max_" + m[1] + "x"
	}
	if name != "" {
		return name
	}
	if strings.Contains(tier, "pro") {
		return "pro"
	}
	return ""
}

// parseClaudeConfig reads a full or slimmed ~/.claude.json snapshot and extracts
// cached plan-limit utilization readings.
func (r *Registry) parseClaudeConfig(_ context.Context, in FileInput) (*store.ParsedFileBundle, error) {
	raw, err := os.ReadFile(in.AbsPath)
	if err != nil {
		return nil, err
	}
	var doc struct {
		CachedUsageUtilization *struct {
			FetchedAtMs int64 `json:"fetchedAtMs"`
			Utilization map[string]json.RawMessage `json:"utilization"`
		} `json:"cachedUsageUtilization"`
		OAuthAccount *struct {
			PlanDisplayName           string `json:"planDisplayName"`
			OrganizationRateLimitTier string `json:"organizationRateLimitTier"`
			UserRateLimitTier         string `json:"userRateLimitTier"`
		} `json:"oauthAccount"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.CachedUsageUtilization == nil {
		return &store.ParsedFileBundle{}, nil
	}

	at := time.Now().UTC()
	if doc.CachedUsageUtilization.FetchedAtMs > 0 {
		at = time.UnixMilli(doc.CachedUsageUtilization.FetchedAtMs).UTC()
	}
	plan := ""
	if doc.OAuthAccount != nil {
		plan = claudePlanFromAccount(
			doc.OAuthAccount.PlanDisplayName,
			doc.OAuthAccount.OrganizationRateLimitTier,
			doc.OAuthAccount.UserRateLimitTier,
		)
	}
	if plan == "" {
		plan = "unknown"
	}

	var readings []protocol.LimitReadingRecord
	seen := make(map[string]bool)
	knownWindows := []string{
		"five_hour", "seven_day", "seven_day_opus", "seven_day_sonnet",
		"seven_day_oauth_apps", "seven_day_cowork",
	}
	for _, win := range knownWindows {
		rawWin, ok := doc.CachedUsageUtilization.Utilization[win]
		if !ok {
			continue
		}
		var item struct {
			Utilization *float64 `json:"utilization"`
			ResetsAt    any      `json:"resets_at"`
		}
		if json.Unmarshal(rawWin, &item) == nil && item.Utilization != nil {
			seen[win] = true
			readings = append(readings, protocol.LimitReadingRecord{
				ID:           stableID("lr", in.DeviceID, "claude-config", win, at.Format(time.RFC3339)),
				DeviceID:     in.DeviceID,
				SourceFileID: in.FileID,
				Timestamp:    at,
				Provider:     "claude",
				LimitID:      "claude",
				WindowName:   win,
				UsedPercent:  *item.Utilization,
				ResetsAt:     parseAnyTimePtr(item.ResetsAt),
				PlanType:     plan,
				Source:       "claude-config",
			})
		}
	}

	if rawLimits, ok := doc.CachedUsageUtilization.Utilization["limits"]; ok {
		var list []struct {
			Kind     string   `json:"kind"`
			Percent  *float64 `json:"percent"`
			ResetsAt any      `json:"resets_at"`
			Scope    *struct {
				Model *struct {
					DisplayName string `json:"display_name"`
				} `json:"model"`
			} `json:"scope"`
		}
		if json.Unmarshal(rawLimits, &list) == nil {
			for _, it := range list {
				if it.Percent == nil {
					continue
				}
				win := ""
				switch it.Kind {
				case "weekly_all":
					win = "seven_day"
				case "weekly_scoped":
					if it.Scope != nil && it.Scope.Model != nil && strings.TrimSpace(it.Scope.Model.DisplayName) != "" {
						win = "seven_day_scoped_" + strings.ToLower(strings.TrimSpace(it.Scope.Model.DisplayName))
					}
				}
				if win == "" || seen[win] {
					continue
				}
				seen[win] = true
				readings = append(readings, protocol.LimitReadingRecord{
					ID:           stableID("lr", in.DeviceID, "claude-config", win, at.Format(time.RFC3339)),
					DeviceID:     in.DeviceID,
					SourceFileID: in.FileID,
					Timestamp:    at,
					Provider:     "claude",
					LimitID:      "claude",
					WindowName:   win,
					UsedPercent:  *it.Percent,
					ResetsAt:     parseAnyTimePtr(it.ResetsAt),
					PlanType:     plan,
					Source:       "claude-config",
				})
			}
		}
	}

	return &store.ParsedFileBundle{LimitReadings: readings}, nil
}

// parseLimitsFile handles collector-generated limits.jsonl, CodexBar history/<provider>.json,
// and T3 provider logs containing rate_limit_event / account/rateLimits/updated lines.
func (r *Registry) parseLimitsFile(ctx context.Context, in FileInput) (*store.ParsedFileBundle, error) {
	lower := strings.ToLower(in.RelPath)
	if strings.HasSuffix(lower, ".json") {
		return r.parseCodexBarHistory(in)
	}

	rc, err := openMaybeZstd(in.AbsPath)
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	var readings []protocol.LimitReadingRecord
	var events []protocol.LimitEventRecord

	err = scanJSONL(rc, func(lineNum int, raw []byte) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var rec struct {
			TS          string   `json:"ts"`
			Provider    string   `json:"provider"`
			LimitID     string   `json:"limit_id"`
			Window      string   `json:"window"`
			UsedPercent *float64 `json:"used_percent"`
			ResetsAt    any      `json:"resets_at"`
			Plan        string   `json:"plan"`
			Source      string   `json:"source"`
			Kind        string   `json:"kind"`
			Model       string   `json:"model"`
			Harness     string   `json:"harness"`
			Attempts    int      `json:"attempts"`
		}
		if json.Unmarshal(raw, &rec) != nil {
			return nil
		}
		ts := parseFlexibleTime(rec.TS)
		if ts.IsZero() || rec.Provider == "" {
			return nil
		}
		prov := strings.ToLower(strings.TrimSpace(rec.Provider))
		src := strings.TrimSpace(rec.Source)
		if src == "" {
			src = "collector"
		}
		if rec.Kind != "" {
			events = append(events, protocol.LimitEventRecord{
				ID:           stableID("le", in.DeviceID, in.RelPath, fmt.Sprintf("%d", lineNum)),
				DeviceID:     in.DeviceID,
				SourceFileID: in.FileID,
				Timestamp:    ts,
				Provider:     prov,
				WindowName:   strings.ToLower(strings.TrimSpace(rec.Window)),
				Kind:         strings.ToLower(strings.TrimSpace(rec.Kind)),
				ResetsAt:     parseAnyTimePtr(rec.ResetsAt),
				Model:        rec.Model,
				PlanType:     strings.ToLower(strings.TrimSpace(rec.Plan)),
				Harness:      rec.Harness,
				Attempts:     max(1, rec.Attempts),
				Source:       src,
			})
			return nil
		}
		if rec.UsedPercent == nil || rec.Window == "" {
			return nil
		}
		readings = append(readings, protocol.LimitReadingRecord{
			ID:           stableID("lr", in.DeviceID, in.RelPath, fmt.Sprintf("%d", lineNum), prov, rec.Window),
			DeviceID:     in.DeviceID,
			SourceFileID: in.FileID,
			Timestamp:    ts,
			Provider:     prov,
			LimitID:      strings.ToLower(strings.TrimSpace(rec.LimitID)),
			WindowName:   strings.ToLower(strings.TrimSpace(rec.Window)),
			UsedPercent:  *rec.UsedPercent,
			ResetsAt:     parseAnyTimePtr(rec.ResetsAt),
			PlanType:     strings.ToLower(strings.TrimSpace(rec.Plan)),
			Source:       src,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &store.ParsedFileBundle{
		LimitReadings: readings,
		LimitEvents:   events,
	}, nil
}

func (r *Registry) parseCodexBarHistory(in FileInput) (*store.ParsedFileBundle, error) {
	raw, err := os.ReadFile(in.AbsPath)
	if err != nil {
		return nil, err
	}
	provider := strings.TrimSuffix(strings.ToLower(filepath.Base(in.RelPath)), ".json")
	var doc struct {
		Accounts map[string][]struct {
			Name          string `json:"name"`
			WindowMinutes int    `json:"windowMinutes"`
			Entries       []struct {
				CapturedAt  string   `json:"capturedAt"`
				UsedPercent *float64 `json:"usedPercent"`
				ResetsAt    any      `json:"resetsAt"`
			} `json:"entries"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return &store.ParsedFileBundle{}, nil
	}
	var readings []protocol.LimitReadingRecord
	for acct, series := range doc.Accounts {
		for _, item := range series {
			win := fmt.Sprintf("codexbar:%s:%dm", strings.ToLower(item.Name), item.WindowMinutes)
			for idx, entry := range item.Entries {
				if entry.UsedPercent == nil {
					continue
				}
				ts := parseFlexibleTime(entry.CapturedAt)
				if ts.IsZero() {
					continue
				}
				readings = append(readings, protocol.LimitReadingRecord{
					ID:           stableID("lr", in.DeviceID, "codexbar", provider, acct, win, fmt.Sprintf("%d", idx), entry.CapturedAt),
					DeviceID:     in.DeviceID,
					SourceFileID: in.FileID,
					Timestamp:    ts,
					Provider:     provider,
					LimitID:      provider,
					WindowName:   win,
					UsedPercent:  *entry.UsedPercent,
					ResetsAt:     parseAnyTimePtr(entry.ResetsAt),
					Source:       "codexbar",
				})
			}
		}
	}
	return &store.ParsedFileBundle{LimitReadings: readings}, nil
}

// parseAntigravityLog parses Antigravity CLI glog files for quota exhaustion rejections.
func (r *Registry) parseAntigravityLog(ctx context.Context, in FileInput) (*store.ParsedFileBundle, error) {
	f, err := os.Open(in.AbsPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	fm := agyFileDateRE.FindStringSubmatch(filepath.Base(in.RelPath))
	year := time.Now().Year()
	fmonth := int(time.Now().Month())
	if len(fm) == 4 {
		if y, err := strconv.Atoi(fm[1]); err == nil {
			year = y
		}
		if mo, err := strconv.Atoi(fm[2]); err == nil {
			fmonth = mo
		}
	}

	var events []protocol.LimitEventRecord
	var prevTS time.Time
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		line := sc.Text()
		low := strings.ToLower(line)
		if !strings.Contains(low, "resets in") || !strings.Contains(low, "quota") {
			continue
		}
		m := agyLogLineRE.FindStringSubmatch(line)
		if len(m) != 6 {
			continue
		}
		mo, _ := strconv.Atoi(m[1])
		day, _ := strconv.Atoi(m[2])
		hr, _ := strconv.Atoi(m[3])
		mi, _ := strconv.Atoi(m[4])
		sec, _ := strconv.Atoi(m[5])
		y := year
		if mo < fmonth {
			y++
		}
		ts := time.Date(y, time.Month(mo), day, hr, mi, sec, 0, time.Local).UTC()
		if !prevTS.IsZero() && ts.Sub(prevTS).Abs() < 2*time.Second {
			continue
		}
		prevTS = ts

		var resetsAt *time.Time
		if dm := agyResetDurRE.FindStringSubmatch(line); len(dm) == 2 {
			if dur := parseHMSDuration(dm[1]); dur > 0 {
				rt := ts.Add(dur)
				resetsAt = &rt
			}
		}
		events = append(events, protocol.LimitEventRecord{
			ID:           stableID("le", in.DeviceID, "agy-log", filepath.Base(in.RelPath), ts.Format(time.RFC3339)),
			DeviceID:     in.DeviceID,
			SourceFileID: in.FileID,
			Timestamp:    ts,
			Provider:     "antigravity",
			Kind:         "hit",
			ResetsAt:     resetsAt,
			Harness:      protocol.SourceAntigravity,
			Attempts:     1,
			Source:       "agy-log",
		})
	}
	return &store.ParsedFileBundle{LimitEvents: events}, nil
}

func parseHMSDuration(s string) time.Duration {
	var total time.Duration
	for _, m := range durPartRE.FindAllStringSubmatch(strings.ToLower(s), -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		switch m[2] {
		case "h":
			total += time.Duration(n) * time.Hour
		case "m":
			total += time.Duration(n) * time.Minute
		case "s":
			total += time.Duration(n) * time.Second
		}
	}
	return total
}

func parseAnyTimePtr(v any) *time.Time {
	switch x := v.(type) {
	case float64:
		if x <= 0 {
			return nil
		}
		if x > 1e14 {
			x /= 1e6
		} else if x > 1e11 {
			x /= 1e3
		}
		t := time.Unix(int64(x), 0).UTC()
		return &t
	case int64:
		return parseAnyTimePtr(float64(x))
	case string:
		t := parseFlexibleTime(x)
		if !t.IsZero() {
			return &t
		}
	}
	return nil
}
