package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lancewilhelm/ai-ledger/internal/archive"
	"github.com/lancewilhelm/ai-ledger/internal/collector"
	"github.com/lancewilhelm/ai-ledger/internal/pricing"
	"github.com/lancewilhelm/ai-ledger/internal/protocol"
	"github.com/lancewilhelm/ai-ledger/internal/server"
	"github.com/lancewilhelm/ai-ledger/internal/store"
)

func TestEndToEndCollectorIngestAndAPI(t *testing.T) {
	srvDir := t.TempDir()
	st, err := store.OpenSQLite(filepath.Join(srvDir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	arch, err := archive.New(filepath.Join(srvDir, "archive"), true)
	if err != nil {
		t.Fatal(err)
	}
	calc := pricing.NewCalculator()
	srv := server.New(server.Config{
		SyncParseDefault: true,
		EventDebounce:    25 * time.Millisecond,
	}, st, arch, calc)
	defer srv.Close()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Create device token
	plainTok, hashTok, err := server.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	dev, err := st.CreateDevice(context.Background(), "lances-macbook", "lances-macbook", "darwin", "arm64", hashTok)
	if err != nil {
		t.Fatal(err)
	}

	// Verify unauthenticated ingest is rejected
	resp, err := http.Get(ts.URL + "/api/ingest/status?source=codex&path=a.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// Create fake local log tree on "client device"
	clientDir := t.TempDir()
	codexSessDir := filepath.Join(clientDir, "codex", "sessions", "2026", "11", "24")
	claudeProjDir := filepath.Join(clientDir, "claude", "projects", "-Users-lance-projects-ai-ledger")
	if err := os.MkdirAll(codexSessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(claudeProjDir, 0o755); err != nil {
		t.Fatal(err)
	}

	codexFile := filepath.Join(codexSessDir, "rollout-1.jsonl")
	codexChunk1 := `{"timestamp":"2026-11-24T10:00:00Z","type":"session_meta","payload":{"session_id":"cx-1","cwd":"/Users/lance/projects/ai-ledger"}}
{"timestamp":"2026-11-24T10:00:01Z","type":"turn_context","payload":{"model":"gpt-6.2-sol"}}
{"timestamp":"2026-11-24T10:00:02Z","type":"response_item","payload":{"type":"message","id":"m1","role":"user","content":[{"type":"input_text","text":"Export API_KEY=sk-proj-abcdefghijklmnopqrstuvwxyz123456 safely"}]}}
{"timestamp":"2026-11-24T10:00:05Z","type":"token_usage_record","payload":{"session_id":"cx-1","response_id":"r1","usage":{"input_tokens":5000,"cached_input_tokens":1000,"output_tokens":300,"reasoning_output_tokens":50,"total_tokens":5300}}}
`
	if err := os.WriteFile(codexFile, []byte(codexChunk1), 0o644); err != nil {
		t.Fatal(err)
	}

	claudeFile := filepath.Join(claudeProjDir, "cl-1.jsonl")
	claudeData := `{"type":"user","uuid":"u1","sessionId":"cl-1","cwd":"/Users/lance/projects/ai-ledger","timestamp":"2026-11-24T11:00:00Z","message":{"role":"user","content":"Design SQLite schema"}}
{"type":"assistant","uuid":"a1","sessionId":"cl-1","requestId":"req_9","timestamp":"2026-11-24T11:00:05Z","message":{"id":"msg_9","model":"claude-opus-5-5","role":"assistant","content":[{"type":"text","text":"Here is the SQLite WAL schema"}],"usage":{"input_tokens":100,"cache_read_input_tokens":2000,"cache_creation_input_tokens":500,"output_tokens":400}}}
`
	if err := os.WriteFile(claudeFile, []byte(claudeData), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := collector.Config{
		ServerURL:      ts.URL,
		DeviceToken:    plainTok,
		StatePath:      filepath.Join(clientDir, "state.json"),
		ChunkSizeBytes: 1024, // small chunks to exercise multi-chunk upload!
		Sources: collector.SourcesConfig{
			CodexDir:      filepath.Join(clientDir, "codex"),
			ClaudeDir:     filepath.Join(clientDir, "claude"),
			DisableAG:     true,
			DisableT3:     true,
			DisableHermes: true,
		},
	}

	cState, err := collector.LoadState(cfg.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	syncer := collector.NewSyncer(cfg, cState, nil, false)

	// Pass 1: initial sync
	stats1, err := syncer.SyncOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats1.UploadedFiles != 2 || stats1.Errors != 0 {
		t.Fatalf("unexpected pass 1 stats: %+v", stats1)
	}

	// Pass 2: unchanged -> 0 uploads
	stats2, err := syncer.SyncOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats2.UploadedFiles != 0 || stats2.Skipped != 2 {
		t.Fatalf("expected 0 uploads on unchanged pass, got %+v", stats2)
	}

	// Pass 3: append a second API call to Codex file
	codexChunk2 := `{"timestamp":"2026-11-24T10:05:00Z","type":"token_usage_record","payload":{"session_id":"cx-1","response_id":"r2","usage":{"input_tokens":6000,"cached_input_tokens":4000,"output_tokens":200,"reasoning_output_tokens":20,"total_tokens":6200}}}
`
	f, err := os.OpenFile(codexFile, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(codexChunk2)
	f.Close()

	stats3, err := syncer.SyncOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats3.UploadedFiles != 1 || stats3.UploadedBytes != int64(len(codexChunk2)) {
		t.Fatalf("expected incremental append of %d bytes, got %+v", len(codexChunk2), stats3)
	}

	// Query /api/overview
	ov := getJSON[protocol.OverviewResponse](t, ts.URL+"/api/overview")
	if ov.Totals.SessionCount != 2 {
		t.Errorf("expected 2 sessions, got %d", ov.Totals.SessionCount)
	}

	// Query /api/wrapped
	wr := getJSON[protocol.WrappedResponse](t, ts.URL+"/api/wrapped?tz_offset=0")
	if wr.Events != 3 || wr.Sessions != 2 {
		t.Errorf("unexpected wrapped response: events=%d sessions=%d", wr.Events, wr.Sessions)
	}
	if len(wr.Hours) != 24 || len(wr.Weekdays) != 7 {
		t.Errorf("expected 24 hours and 7 weekdays in wrapped, got %d / %d", len(wr.Hours), len(wr.Weekdays))
	}
	if ov.Totals.APICallCount != 3 {
		t.Errorf("expected 3 API calls (2 codex + 1 claude), got %d", ov.Totals.APICallCount)
	}
	// Codex uncached: (5000-1000) + (6000-4000) = 6000; Claude uncached: 100 -> 6100
	if ov.Totals.InputTokens != 6100 {
		t.Errorf("expected 6100 uncached input tokens, got %d", ov.Totals.InputTokens)
	}
	if ov.Archive.TotalFiles != 2 || ov.Archive.ParsedFiles != 2 {
		t.Errorf("unexpected archive summary: %+v", ov.Archive)
	}
	if ov.Archive.LastUpdatedAt == nil {
		t.Errorf("expected archive.last_updated_at to be populated")
	}

	// Verify /api/filters reports last_updated_at
	filt := getJSON[protocol.FilterOptions](t, ts.URL+"/api/filters")
	if filt.LastUpdatedAt == nil {
		t.Errorf("expected /api/filters last_updated_at to be populated")
	}

	// Verify date range filter includes sessions updated inside the range even if started earlier
	// (Codex session started 10:00:00Z, updated 10:05:00Z; Claude session started 11:00:00Z)
	midRange := getJSON[struct {
		Sessions []protocol.SessionSummary `json:"sessions"`
		Total    int64                     `json:"total"`
	}](t, ts.URL+"/api/sessions?from=2026-11-24T10:03:00Z&to=2026-11-24T10:30:00Z")
	if midRange.Total != 1 || len(midRange.Sessions) != 1 || midRange.Sessions[0].Harness != protocol.SourceCodex {
		t.Errorf("expected Codex session active between 10:03 and 10:30 to match date filter, got total=%d sessions=%+v", midRange.Total, midRange.Sessions)
	}

	// Query /api/timeseries
	tsResp := getJSON[struct {
		Points []protocol.TimeseriesPoint `json:"points"`
	}](t, ts.URL+"/api/timeseries?bucket=day&group_by=harness")
	if len(tsResp.Points) != 2 {
		t.Errorf("expected 2 timeseries points (codex + claude), got %d", len(tsResp.Points))
	}

	// Day buckets follow the caller's UTC offset. At UTC-11:00 the Codex calls
	// (10:00Z, 10:05Z) fall on Nov 23 and the Claude call (11:00Z) falls on Nov 24.
	tzResp := getJSON[struct {
		Points []protocol.TimeseriesPoint `json:"points"`
	}](t, ts.URL+"/api/timeseries?bucket=day&group_by=harness&tz_offset=-660")
	gotDays := map[string]string{}
	for _, p := range tzResp.Points {
		gotDays[p.Group] = p.Bucket
	}
	if gotDays[protocol.SourceCodex] != "2026-11-23" || gotDays[protocol.SourceClaude] != "2026-11-24" {
		t.Errorf("unexpected tz-shifted day buckets: %+v", gotDays)
	}

	// Week buckets are keyed by the local date of the week's Monday (Tue Nov 24 -> Mon Nov 23).
	wkResp := getJSON[struct {
		Points []protocol.TimeseriesPoint `json:"points"`
	}](t, ts.URL+"/api/timeseries?bucket=week")
	if len(wkResp.Points) != 1 || wkResp.Points[0].Bucket != "2026-11-23" || wkResp.Points[0].APICallCount != 3 {
		t.Errorf("unexpected week buckets: %+v", wkResp.Points)
	}

	// Query /api/search (FTS5)
	searchResp := getJSON[struct {
		Hits []protocol.SearchHit `json:"hits"`
	}](t, ts.URL+"/api/search?q=SQLite+WAL")
	if len(searchResp.Hits) != 1 {
		t.Errorf("expected 1 FTS search hit, got %d", len(searchResp.Hits))
	}

	// Query /api/sessions & drill down
	sessResp := getJSON[struct {
		Sessions []protocol.SessionSummary `json:"sessions"`
		Total    int64                     `json:"total"`
	}](t, ts.URL+"/api/sessions")
	if sessResp.Total != 2 || len(sessResp.Sessions) != 2 {
		t.Fatalf("expected 2 sessions, got %d", sessResp.Total)
	}
	detail := getJSON[protocol.SessionDetail](t, ts.URL+"/api/sessions/"+sessResp.Sessions[0].ID)
	if len(detail.Messages) == 0 || len(detail.Usage) == 0 {
		t.Errorf("expected session messages & usage, got msgs=%d usage=%d", len(detail.Messages), len(detail.Usage))
	}

	// Verify /api/export/training redacts the sk-proj-... secret!
	expResp, err := http.Get(ts.URL + "/api/export/training?redact=true")
	if err != nil {
		t.Fatal(err)
	}
	expBody, _ := io.ReadAll(expResp.Body)
	expResp.Body.Close()
	if strings.Contains(string(expBody), "sk-proj-abcdefghijklmnopqrstuvwxyz123456") {
		t.Errorf("expected secret to be redacted in training export")
	}
	if !strings.Contains(string(expBody), "[REDACTED") {
		t.Errorf("expected redaction marker in training export: %s", string(expBody))
	}

	// Verify raw download still preserves original unredacted raw archive!
	var codexSessID string
	for _, s := range sessResp.Sessions {
		if s.Harness == protocol.SourceCodex {
			codexSessID = s.ID
		}
	}
	rawResp, err := http.Get(ts.URL + "/api/sessions/" + codexSessID + "/raw")
	if err != nil {
		t.Fatal(err)
	}
	rawBody, _ := io.ReadAll(rawResp.Body)
	rawResp.Body.Close()
	if !strings.Contains(string(rawBody), "sk-proj-abcdefghijklmnopqrstuvwxyz123456") {
		t.Errorf("raw archive should remain lossless and untouched")
	}

	// Verify /api/admin/reparse succeeds cleanly
	repReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/admin/reparse", strings.NewReader("{}"))
	repResp, err := http.DefaultClient.Do(repReq)
	if err != nil {
		t.Fatal(err)
	}
	repBody, _ := io.ReadAll(repResp.Body)
	repResp.Body.Close()
	if repResp.StatusCode != http.StatusOK || !strings.Contains(string(repBody), `"parsed":2`) {
		t.Errorf("unexpected reparse response %d: %s", repResp.StatusCode, string(repBody))
	}

	// Verify /api/pricing, manual override upsert + immediate recalculation, and delete/revert
	pr0 := getJSON[protocol.PricingResponse](t, ts.URL+"/api/pricing")
	if len(pr0.ObservedModels) != 2 || len(pr0.Sources) == 0 {
		t.Fatalf("expected 2 observed models and sources, got models=%d sources=%d", len(pr0.ObservedModels), len(pr0.Sources))
	}
	origCost := ov.Totals.EstimatedCostUSD

	putReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/admin/pricing/overrides", strings.NewReader(`{
		"model": "gpt-6.2-sol",
		"input_per_m": 100.0,
		"cached_input_per_m": 10.0,
		"cache_write_5m_per_m": 125.0,
		"cache_write_1h_per_m": 200.0,
		"output_per_m": 500.0,
		"notes": "Test override",
		"recalculate": true
	}`))
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil {
		t.Fatal(err)
	}
	putBody, _ := io.ReadAll(putResp.Body)
	putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT pricing override HTTP %d: %s", putResp.StatusCode, string(putBody))
	}

	ovAfter := getJSON[protocol.OverviewResponse](t, ts.URL+"/api/overview")
	if ovAfter.Totals.EstimatedCostUSD <= origCost {
		t.Errorf("expected overview cost to increase after 10x override: before=%f after=%f", origCost, ovAfter.Totals.EstimatedCostUSD)
	}

	pr1 := getJSON[protocol.PricingResponse](t, ts.URL+"/api/pricing")
	if len(pr1.Overrides) != 1 || pr1.Overrides[0].Model != "gpt-6.2-sol" {
		t.Fatalf("expected 1 override for gpt-6.2-sol, got %+v", pr1.Overrides)
	}

	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/admin/pricing/overrides?model=gpt-6.2-sol&recalculate=true", nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE pricing override HTTP %d", delResp.StatusCode)
	}
	ovReverted := getJSON[protocol.OverviewResponse](t, ts.URL+"/api/overview")
	if ovReverted.Totals.EstimatedCostUSD != origCost {
		t.Errorf("expected cost to revert to %f, got %f", origCost, ovReverted.Totals.EstimatedCostUSD)
	}

	// Verify /api/events SSE stream emits live update when server data changes
	sseCtx, sseCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/events", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("GET /api/events: %v", err)
	}
	defer sseResp.Body.Close()
	if ct := sseResp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream content-type, got %q", ct)
	}
	reader := bufio.NewReader(sseResp.Body)
	// Read initial ": connected" comment line
	if line, err := reader.ReadString('\n'); err != nil || !strings.HasPrefix(line, ": connected") {
		t.Fatalf("expected SSE connected comment, got %q (err=%v)", line, err)
	}
	// Trigger a recalculate update and verify an SSE update event arrives
	recalcReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/admin/pricing/recalculate", strings.NewReader("{}"))
	recalcResp, err := http.DefaultClient.Do(recalcReq)
	if err != nil {
		t.Fatal(err)
	}
	recalcResp.Body.Close()

	gotEvent := false
	for i := 0; i < 6; i++ {
		line, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		if strings.HasPrefix(line, "event: update") {
			gotEvent = true
			break
		}
	}
	if !gotEvent {
		t.Fatalf("expected SSE 'event: update' after server change")
	}

	_ = dev
}

func getJSON[T any](t *testing.T, url string) T {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s HTTP %d: %s", url, resp.StatusCode, string(body))
	}
	var out T
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode %s: %v\nbody: %s", url, err, string(body))
	}
	return out
}
