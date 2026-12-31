package protocol

import "time"

// FileKind describes the format/mutability of an uploaded raw file.
const (
	FileKindJSONL          = "jsonl"
	FileKindJSONLZst       = "jsonl_zst"
	FileKindSQLiteSnapshot = "sqlite_snapshot"
	FileKindJSON           = "json"
	FileKindOther          = "other"
)

// Source names for known AI harnesses/tools.
const (
	SourceCodex          = "codex"
	SourceCodexMeta      = "codex_meta"
	SourceClaude         = "claude"
	SourceClaudeMeta     = "claude_meta"
	SourceAntigravity    = "antigravity"
	SourceAntigravityDB  = "antigravity_db"
	SourceAntigravityLog = "antigravity_log"
	SourceT3             = "t3"
	SourceHermes         = "hermes"
	SourceSkishes        = "skishes"
	SourceOpenCode       = "opencode"
	SourceZed            = "zed"
	SourceVSCodeChat     = "vscode_chat"
	SourceCopilotCLI     = "copilot_cli"
	SourceRates          = "rates"
	SourceClaudeConfig   = "claude_config"
	SourceLimits         = "limits"
)

// IngestStatusResponse reports the server's current byte offset and hash for a file,
// allowing the collector to resume incremental uploads cleanly.
type IngestStatusResponse struct {
	Exists       bool   `json:"exists"`
	FileID       string `json:"file_id,omitempty"`
	ByteSize     int64  `json:"byte_size"`
	SHA256       string `json:"sha256,omitempty"`
	HeaderSHA256 string `json:"header_sha256,omitempty"`
	ParseStatus  string `json:"parse_status,omitempty"`
}

// IngestChunkResponse is returned after uploading a chunk or snapshot.
type IngestChunkResponse struct {
	FileID          string `json:"file_id"`
	ByteSize        int64  `json:"byte_size"`
	SHA256          string `json:"sha256"`
	HeaderSHA256    string `json:"header_sha256,omitempty"`
	ParseQueued     bool   `json:"parse_queued"`
	Duplicate       bool   `json:"duplicate,omitempty"`
	ArchivedVersion string `json:"archived_version,omitempty"`
}

// DeviceInfo represents a collector device.
type DeviceInfo struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Hostname      string     `json:"hostname"`
	OS            string     `json:"os"`
	Arch          string     `json:"arch"`
	CreatedAt     time.Time  `json:"created_at"`
	LastSeenAt    *time.Time `json:"last_seen_at,omitempty"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
	FileCount     int64      `json:"file_count"`
	ArchiveBytes  int64      `json:"archive_bytes"`
	SessionCount  int64      `json:"session_count"`
	TotalTokens   int64      `json:"total_tokens"`
	EstimatedCost float64    `json:"estimated_cost_usd"`
}

// RawFileRecord represents a single archived raw file from a device.
type RawFileRecord struct {
	ID           string     `json:"id"`
	DeviceID     string     `json:"device_id"`
	DeviceName   string     `json:"device_name,omitempty"`
	Source       string     `json:"source"`
	RelPath      string     `json:"rel_path"`
	FileKind     string     `json:"file_kind"`
	ArchivePath  string     `json:"archive_path"`
	ByteSize     int64      `json:"byte_size"`
	SHA256       string     `json:"sha256"`
	HeaderSHA256 string     `json:"header_sha256,omitempty"`
	ParseStatus  string     `json:"parse_status"`
	ParseError   string     `json:"parse_error,omitempty"`
	ParsedAt     *time.Time `json:"parsed_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// SessionSummary is the normalized metadata & rolled-up usage for one conversation/session.
type SessionSummary struct {
	ID                   string     `json:"id"`
	NativeID             string     `json:"native_id"`
	DeviceID             string     `json:"device_id"`
	DeviceName           string     `json:"device_name,omitempty"`
	Harness              string     `json:"harness"`
	SourceFileID         string     `json:"source_file_id"`
	ProjectPath          string     `json:"project_path"`
	ProjectName          string     `json:"project_name"`
	GitBranch            string     `json:"git_branch,omitempty"`
	Title                string     `json:"title"`
	ModelPrimary         string     `json:"model_primary"`
	Models               []string   `json:"models,omitempty"` // every model used, primary first, then by tokens
	ParentSessionID      string     `json:"parent_session_id,omitempty"`
	IsSidechain          bool       `json:"is_sidechain"`
	Originator           string     `json:"originator,omitempty"`
	StartedAt            time.Time  `json:"started_at"`
	EndedAt              *time.Time `json:"ended_at,omitempty"`
	MessageCount         int        `json:"message_count"`
	ToolCallCount        int        `json:"tool_call_count"`
	APICallCount         int        `json:"api_call_count"`
	InputTokens          int64      `json:"input_tokens"`
	CachedInputTokens    int64      `json:"cached_input_tokens"`
	CacheWrite5mTokens   int64      `json:"cache_write_5m_tokens"`
	CacheWrite1hTokens   int64      `json:"cache_write_1h_tokens"`
	OutputTokens         int64      `json:"output_tokens"`
	ReasoningTokens      int64      `json:"reasoning_tokens"`
	TotalTokens          int64      `json:"total_tokens"`
	EstimatedCostUSD     float64    `json:"estimated_cost_usd"`
	ReportedCostUSD      *float64   `json:"reported_cost_usd,omitempty"`
	MetadataJSON         string     `json:"metadata_json,omitempty"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

// MessageRecord is a single normalized conversation turn/message.
type MessageRecord struct {
	ID              string     `json:"id"`
	SessionID       string     `json:"session_id"`
	Ordinal         int        `json:"ordinal"`
	NativeMessageID string     `json:"native_message_id,omitempty"`
	ParentMessageID string     `json:"parent_message_id,omitempty"`
	Role            string     `json:"role"`
	Model           string     `json:"model,omitempty"`
	ContentText     string     `json:"content_text"`
	ThinkingText    string     `json:"thinking_text,omitempty"`
	ContentJSON     string     `json:"content_json,omitempty"`
	StopReason      string     `json:"stop_reason,omitempty"`
	Timestamp       *time.Time `json:"timestamp,omitempty"`
	DurationMs      int64      `json:"duration_ms,omitempty"`
	MetadataJSON    string     `json:"metadata_json,omitempty"`
}

// ToolCallRecord is a normalized tool invocation + output.
type ToolCallRecord struct {
	ID         string     `json:"id"`
	SessionID  string     `json:"session_id"`
	MessageID  string     `json:"message_id,omitempty"`
	Ordinal    int        `json:"ordinal"`
	CallID     string     `json:"call_id,omitempty"`
	ToolName   string     `json:"tool_name"`
	InputJSON  string     `json:"input_json,omitempty"`
	OutputText string     `json:"output_text,omitempty"`
	Status     string     `json:"status,omitempty"`
	IsError    bool       `json:"is_error"`
	Timestamp  *time.Time `json:"timestamp,omitempty"`
	DurationMs int64      `json:"duration_ms,omitempty"`
}

// UsageEventRecord represents one billed LLM API call.
// Token accounting convention:
//   - InputTokens: uncached input tokens only
//   - CachedInputTokens: cache read tokens
//   - CacheWrite5mTokens / CacheWrite1hTokens: cache creation tokens
//   - OutputTokens: total output tokens billed (includes ReasoningTokens)
//   - ReasoningTokens: subset of OutputTokens spent on reasoning/thinking
type UsageEventRecord struct {
	ID                 string    `json:"id"`
	SessionID          string    `json:"session_id"`
	DeviceID           string    `json:"device_id"`
	Harness            string    `json:"harness"`
	Model              string    `json:"model"`
	RequestID          string    `json:"request_id,omitempty"`
	Timestamp          time.Time `json:"timestamp"`
	InputTokens        int64     `json:"input_tokens"`
	CachedInputTokens  int64     `json:"cached_input_tokens"`
	CacheWrite5mTokens int64     `json:"cache_write_5m_tokens"`
	CacheWrite1hTokens int64     `json:"cache_write_1h_tokens"`
	OutputTokens       int64     `json:"output_tokens"`
	ReasoningTokens    int64     `json:"reasoning_tokens"`
	WebSearchRequests  int       `json:"web_search_requests,omitempty"`
	WebFetchRequests   int       `json:"web_fetch_requests,omitempty"`
	ContextWindow      int64     `json:"context_window,omitempty"`
	Effort             string    `json:"effort,omitempty"`
	ServiceTier        string    `json:"service_tier,omitempty"`
	EstimatedCostUSD   float64   `json:"estimated_cost_usd"`
	WaitMs             int64     `json:"wait_ms,omitempty"`
	TTFTMs             int64     `json:"ttft_ms,omitempty"`
	ThinkMs            int64     `json:"think_ms,omitempty"`
	RawUsageJSON       string    `json:"raw_usage_json,omitempty"`
}

// LimitReadingRecord is a unified plan-limit utilization reading across providers and sources.
type LimitReadingRecord struct {
	ID           string     `json:"id"`
	DeviceID     string     `json:"device_id"`
	SourceFileID string     `json:"source_file_id,omitempty"`
	SessionID    string     `json:"session_id,omitempty"`
	Timestamp    time.Time  `json:"timestamp"`
	Provider     string     `json:"provider"`
	LimitID      string     `json:"limit_id,omitempty"`
	WindowName   string     `json:"window_name"`
	UsedPercent  float64    `json:"used_percent"`
	ResetsAt     *time.Time `json:"resets_at,omitempty"`
	PlanType     string     `json:"plan_type,omitempty"`
	Source       string     `json:"source,omitempty"`
}

// LimitEventRecord captures moments a plan limit was hit, warned about, or reset.
type LimitEventRecord struct {
	ID           string     `json:"id"`
	DeviceID     string     `json:"device_id"`
	SourceFileID string     `json:"source_file_id,omitempty"`
	SessionID    string     `json:"session_id,omitempty"`
	Timestamp    time.Time  `json:"timestamp"`
	Provider     string     `json:"provider"`
	WindowName   string     `json:"window_name,omitempty"`
	Kind         string     `json:"kind"` // hit | warning | reset
	ResetsAt     *time.Time `json:"resets_at,omitempty"`
	Model        string     `json:"model,omitempty"`
	PlanType     string     `json:"plan_type,omitempty"`
	Harness      string     `json:"harness,omitempty"`
	Attempts     int        `json:"attempts"`
	Source       string     `json:"source,omitempty"`
}

// RateLimitSnapshot captures provider quota/rate-limit telemetry when present (e.g. Codex).
type RateLimitSnapshot struct {
	ID               string    `json:"id"`
	DeviceID         string    `json:"device_id"`
	Harness          string    `json:"harness"`
	SessionID        string    `json:"session_id"`
	Timestamp        time.Time `json:"timestamp"`
	LimitID          string    `json:"limit_id"`
	PlanType         string    `json:"plan_type,omitempty"`
	PrimaryUsedPct   *float64  `json:"primary_used_pct,omitempty"`
	SecondaryUsedPct *float64  `json:"secondary_used_pct,omitempty"`
	RawJSON          string    `json:"raw_json,omitempty"`
}

// T3ThreadLink stores T3 Code metadata used to enrich native Codex/Claude/Antigravity sessions.
type T3ThreadLink struct {
	ThreadID         string    `json:"thread_id"`
	NativeSessionID  string    `json:"native_session_id"`
	DeviceID         string    `json:"device_id"`
	Provider         string    `json:"provider"`
	ProjectID        string    `json:"project_id"`
	ProjectTitle     string    `json:"project_title"`
	WorkspaceRoot    string    `json:"workspace_root"`
	ThreadTitle      string    `json:"thread_title"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// SessionDetail bundles a session with all its messages, tool calls, usage events, and rate limits.
type SessionDetail struct {
	Session    SessionSummary      `json:"session"`
	Messages   []MessageRecord     `json:"messages"`
	ToolCalls  []ToolCallRecord    `json:"tool_calls"`
	Usage      []UsageEventRecord  `json:"usage_events"`
	RateLimits []RateLimitSnapshot `json:"rate_limits,omitempty"`
}

// OverviewResponse summarizes usage metrics for the dashboard header cards & top lists.
type OverviewResponse struct {
	Totals       UsageAggregate   `json:"totals"`
	Archive      ArchiveSummary   `json:"archive"`
	ByHarness    []BreakdownRow   `json:"by_harness"`
	ByModel      []BreakdownRow   `json:"by_model"`
	ByDevice     []BreakdownRow   `json:"by_device"`
	ByProject    []BreakdownRow   `json:"by_project"`
	ByEffort     []BreakdownRow   `json:"by_effort,omitempty"`
}

type ArchiveSummary struct {
	TotalFiles    int64      `json:"total_files"`
	TotalBytes    int64      `json:"total_bytes"`
	ParsedFiles   int64      `json:"parsed_files"`
	ErrorFiles    int64      `json:"error_files"`
	ActiveDevices int64      `json:"active_devices"`
	TotalDevices  int64      `json:"total_devices"`
	LastUpdatedAt *time.Time `json:"last_updated_at,omitempty"`
}

// EnergyEstimate is estimated provider-side electricity use, in watt-hours.
type EnergyEstimate struct {
	EnergyWh     float64 `json:"energy_wh"`
	EnergyLowWh  float64 `json:"energy_low_wh"`
	EnergyHighWh float64 `json:"energy_high_wh"`
}

// Add accumulates another estimate.
func (e *EnergyEstimate) Add(o EnergyEstimate) {
	e.EnergyWh += o.EnergyWh
	e.EnergyLowWh += o.EnergyLowWh
	e.EnergyHighWh += o.EnergyHighWh
}

// EnergyFactors holds the energy per token type, in Wh per 1,000,000 tokens.
type EnergyFactors struct {
	InputPerM       float64 `json:"input_per_m"`
	CacheWritePerM  float64 `json:"cache_write_per_m"`
	CachedInputPerM float64 `json:"cached_input_per_m"`
	OutputPerM      float64 `json:"output_per_m"`
}

// EnergySettings holds the factors behind every energy estimate. The factors describe
// large models. The scales convert them for medium and small models.
type EnergySettings struct {
	Low         EnergyFactors `json:"low"`
	Central     EnergyFactors `json:"central"`
	High        EnergyFactors `json:"high"`
	MediumScale float64       `json:"medium_scale"`
	SmallScale  float64       `json:"small_scale"`
}

// EnergySettingsResponse is returned by GET /api/energy.
type EnergySettingsResponse struct {
	Settings   EnergySettings `json:"settings"`
	Defaults   EnergySettings `json:"defaults"`
	Customized bool           `json:"customized"`
}

type UsageAggregate struct {
	SessionCount       int64   `json:"session_count"`
	MessageCount       int64   `json:"message_count"`
	ToolCallCount      int64   `json:"tool_call_count"`
	APICallCount       int64   `json:"api_call_count"`
	InputTokens        int64   `json:"input_tokens"`
	CachedInputTokens  int64   `json:"cached_input_tokens"`
	CacheWrite5mTokens int64   `json:"cache_write_5m_tokens"`
	CacheWrite1hTokens int64   `json:"cache_write_1h_tokens"`
	OutputTokens       int64   `json:"output_tokens"`
	ReasoningTokens    int64   `json:"reasoning_tokens"`
	TotalTokens        int64   `json:"total_tokens"`
	CacheHitRate       float64 `json:"cache_hit_rate"`
	EstimatedCostUSD   float64 `json:"estimated_cost_usd"`
	ReportedCostUSD    float64 `json:"reported_cost_usd"`
	EnergyEstimate
}

type BreakdownRow struct {
	Key                string  `json:"key"`
	Label              string  `json:"label"`
	SessionCount       int64   `json:"session_count"`
	APICallCount       int64   `json:"api_call_count"`
	InputTokens        int64   `json:"input_tokens"`
	CachedInputTokens  int64   `json:"cached_input_tokens"`
	CacheWrite5mTokens int64   `json:"cache_write_5m_tokens"`
	CacheWrite1hTokens int64   `json:"cache_write_1h_tokens"`
	OutputTokens       int64   `json:"output_tokens"`
	ReasoningTokens    int64   `json:"reasoning_tokens"`
	TotalTokens        int64   `json:"total_tokens"`
	CacheHitRate       float64 `json:"cache_hit_rate"`
	EstimatedCostUSD   float64 `json:"estimated_cost_usd"`
	CostShare          float64 `json:"cost_share"`
	EnergyEstimate
}

type TimeseriesPoint struct {
	Bucket             string  `json:"bucket"`
	Group              string  `json:"group,omitempty"`
	APICallCount       int64   `json:"api_call_count"`
	SessionCount       int64   `json:"session_count"`
	InputTokens        int64   `json:"input_tokens"`
	CachedInputTokens  int64   `json:"cached_input_tokens"`
	CacheWrite5mTokens int64   `json:"cache_write_5m_tokens"`
	CacheWrite1hTokens int64   `json:"cache_write_1h_tokens"`
	OutputTokens       int64   `json:"output_tokens"`
	ReasoningTokens    int64   `json:"reasoning_tokens"`
	TotalTokens        int64   `json:"total_tokens"`
	EstimatedCostUSD   float64 `json:"estimated_cost_usd"`
	EnergyEstimate
}

type SearchHit struct {
	MessageID    string     `json:"message_id"`
	SessionID    string     `json:"session_id"`
	SessionTitle string     `json:"session_title"`
	Harness      string     `json:"harness"`
	ProjectName  string     `json:"project_name"`
	DeviceName   string     `json:"device_name"`
	Model        string     `json:"model"`
	Role         string     `json:"role"`
	Snippet      string     `json:"snippet"`
	Timestamp    *time.Time `json:"timestamp,omitempty"`
}

type FilterOptions struct {
	Harnesses     []string          `json:"harnesses"`
	Models        []string          `json:"models"`
	Devices       []FilterDeviceOpt `json:"devices"`
	Projects      []string          `json:"projects"`
	LastUpdatedAt *time.Time        `json:"last_updated_at,omitempty"`
}

type FilterDeviceOpt struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// PricingOverrideRecord represents a persisted manual pricing override (USD per 1M tokens).
type PricingOverrideRecord struct {
	Model            string    `json:"model"`
	InputPerM        float64   `json:"input_per_m"`
	CachedInputPerM  float64   `json:"cached_input_per_m"`
	CacheWrite5mPerM float64   `json:"cache_write_5m_per_m"`
	CacheWrite1hPerM float64   `json:"cache_write_1h_per_m"`
	OutputPerM       float64   `json:"output_per_m"`
	Notes            string    `json:"notes,omitempty"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// ObservedModelUsage summarizes usage across all recorded events for a model.
type ObservedModelUsage struct {
	Model            string   `json:"model"`
	Harnesses        []string `json:"harnesses"`
	APICallCount     int64    `json:"api_call_count"`
	TotalTokens      int64    `json:"total_tokens"`
	EstimatedCostUSD float64  `json:"estimated_cost_usd"`
}

// PricingSourceInfo describes an active pricing source layer and its model count.
type PricingSourceInfo struct {
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Detail string `json:"detail"`
	Models int    `json:"models"`
}

// ModelRateView exposes a model's active per-million-token pricing and provenance.
type ModelRateView struct {
	Model                string     `json:"model"`
	Harnesses            []string   `json:"harnesses,omitempty"`
	APICallCount         int64      `json:"api_call_count,omitempty"`
	TotalTokens          int64      `json:"total_tokens,omitempty"`
	EstimatedCostUSD     float64    `json:"estimated_cost_usd,omitempty"`
	MatchedKey           string     `json:"matched_key,omitempty"`
	MatchType            string     `json:"match_type"`
	Source               string     `json:"source"`
	SourceDetail         string     `json:"source_detail"`
	IsOverride           bool       `json:"is_override"`
	InputPerM            float64    `json:"input_per_m"`
	CachedInputPerM      float64    `json:"cached_input_per_m"`
	CacheWrite5mPerM     float64    `json:"cache_write_5m_per_m"`
	CacheWrite1hPerM     float64    `json:"cache_write_1h_per_m"`
	OutputPerM           float64    `json:"output_per_m"`
	Notes                string     `json:"notes,omitempty"`
	UpdatedAt            *time.Time `json:"updated_at,omitempty"`
	BaseSource           string     `json:"base_source,omitempty"`
	BaseDetail           string     `json:"base_detail,omitempty"`
	BaseInputPerM        *float64   `json:"base_input_per_m,omitempty"`
	BaseCachedInputPerM  *float64   `json:"base_cached_input_per_m,omitempty"`
	BaseCacheWrite5mPerM *float64   `json:"base_cache_write_5m_per_m,omitempty"`
	BaseCacheWrite1hPerM *float64   `json:"base_cache_write_1h_per_m,omitempty"`
	BaseOutputPerM       *float64   `json:"base_output_per_m,omitempty"`
}

// PricingResponse is returned by GET /api/pricing.
type PricingResponse struct {
	Sources        []PricingSourceInfo     `json:"sources"`
	ObservedModels []ModelRateView         `json:"observed_models"`
	Catalog        []ModelRateView         `json:"catalog"`
	Overrides      []PricingOverrideRecord `json:"overrides"`
}

// --- Wrapped & Subscription Value Types ---

type LimitValueHits struct {
	N            int      `json:"n"`
	Of           int      `json:"of"`
	HoursToReset *float64 `json:"hours_to_reset,omitempty"`
	ResetEarly   int      `json:"reset_early,omitempty"`
}

type LimitValueModel struct {
	Model     string  `json:"model"`
	USDPerPct float64 `json:"usd_per_pct"`
	Points    float64 `json:"points"`
}

type LimitValueMonth struct {
	Month     string  `json:"month"`
	USDPerPct float64 `json:"usd_per_pct"`
	Points    float64 `json:"points"`
}

type LimitValueRow struct {
	Provider      string             `json:"provider"`
	Plan          string             `json:"plan"`
	Window        string             `json:"window"`
	Limit         string             `json:"limit"`
	USDPerPct     *float64           `json:"usd_per_pct"`
	FullWindowUSD *float64           `json:"full_window_usd,omitempty"`
	PctMatched    float64            `json:"pct_matched"`
	PctMoved      float64            `json:"pct_moved"`
	CostMatched   float64            `json:"cost_matched"`
	SetAside      map[string]float64 `json:"set_aside,omitempty"`
	Intervals     int                `json:"intervals"`
	CyclesUsed    int                `json:"cycles_used"`
	Spread        []float64          `json:"spread,omitempty"`
	Confidence    string             `json:"confidence"`
	Why           string             `json:"why,omitempty"`
	Hits          LimitValueHits     `json:"hits"`
	Models        []LimitValueModel  `json:"models,omitempty"`
	ModelsNote    string             `json:"models_note,omitempty"`
	Months        []LimitValueMonth  `json:"months,omitempty"`
	Period        []string           `json:"period,omitempty"`
}

type LimitValueResponse struct {
	Rows  []LimitValueRow `json:"rows"`
	Notes []string        `json:"notes,omitempty"`
}

type LimitHitSummary struct {
	Provider string `json:"provider"`
	Window   string `json:"window"`
	Basis    string `json:"basis"` // logged | reading
	Hits     int    `json:"hits"`
	HitsWin  int    `json:"hits_in_window"`
	Last     string `json:"last,omitempty"`
}

type WrappedTokens struct {
	Input      int64 `json:"input"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Output     int64 `json:"output"`
	Reasoning  int64 `json:"reasoning"`
	Total      int64 `json:"total"`
}

type WrappedPeak struct {
	Agents int    `json:"agents"`
	Day    string `json:"day,omitempty"`
	Minute int    `json:"minute"`
}

type WrappedModelRow struct {
	Model      string   `json:"model"`
	Events     int64    `json:"events"`
	Tokens     int64    `json:"tokens"`
	Output     int64    `json:"output"`
	Cost       float64  `json:"cost"`
	CacheShare *float64 `json:"cache_share,omitempty"`
}

type WrappedHarnessRow struct {
	Harness string  `json:"harness"`
	Events  int64   `json:"events"`
	Tokens  int64   `json:"tokens"`
	Cost    float64 `json:"cost"`
}

type WrappedEffortRow struct {
	Effort string  `json:"effort"`
	Events int64   `json:"events"`
	Cost   float64 `json:"cost"`
}

type WrappedModelEffortRow struct {
	Model     string  `json:"model"`
	Effort    string  `json:"effort"`
	Events    int64   `json:"events"`
	Cost      float64 `json:"cost"`
	Output    int64   `json:"output"`
	Reasoning int64   `json:"reasoning"`
}

type WrappedToolRow struct {
	Tool   string `json:"tool"`
	Calls  int64  `json:"calls"`
	Errors int64  `json:"errors"`
}

type WrappedDayPoint struct {
	Date   string  `json:"date"`
	Label  string  `json:"label"`
	Events int64   `json:"events"`
	Tokens int64   `json:"tokens"`
	Cost   float64 `json:"cost"`
}

type WrappedLatencyRow struct {
	Model   string  `json:"model"`
	Effort  string  `json:"effort"`
	N       int     `json:"n"`
	MedianS float64 `json:"median_s"`
	P90S    float64 `json:"p90_s"`
	MeanS   float64 `json:"mean_s"`
}

type WrappedTurnModelRow struct {
	Model   string  `json:"model"`
	N       int     `json:"n"`
	MedianS float64 `json:"median_s"`
	P90S    float64 `json:"p90_s"`
	Hours   float64 `json:"hours"`
}

type WrappedTurnHist struct {
	EdgesS []int `json:"edges_s"`
	All    []int `json:"all"`
}

type WrappedTurns struct {
	N          int                   `json:"n"`
	MedianS    float64               `json:"median_s"`
	P90S       float64               `json:"p90_s"`
	TotalHours float64               `json:"total_hours"`
	ByModel    []WrappedTurnModelRow `json:"by_model,omitempty"`
	Hist       WrappedTurnHist       `json:"hist"`
}

type WrappedAllTime struct {
	First    string  `json:"first,omitempty"`
	Last     string  `json:"last,omitempty"`
	Events   int64   `json:"events"`
	Sessions int64   `json:"sessions"`
	Tokens   int64   `json:"tokens"`
	Cost     float64 `json:"cost"`
}

type WrappedResponse struct {
	Start         string                  `json:"start"`
	End           string                  `json:"end"`
	WindowDays    int                     `json:"window_days"`
	Days          []string                `json:"days"`
	ActiveDays    int                     `json:"active_days"`
	LongestStreak int                     `json:"longest_streak"`
	Joy           [][]float64             `json:"joy"`
	Peak          WrappedPeak             `json:"peak"`
	DailyPeak     []float64               `json:"daily_peak"`
	AvgDailyPeak  float64                 `json:"avg_daily_peak"`
	Events        int64                   `json:"events"`
	Sessions      int64                   `json:"sessions"`
	Devices       int                     `json:"devices"`
	ToolCalls     int64                   `json:"tool_calls"`
	ModelSwitches int                     `json:"model_switches"`
	Tokens        WrappedTokens           `json:"tokens"`
	Cost          float64                 `json:"cost"`
	Energy        EnergyEstimate          `json:"energy"`
	CacheShare    *float64                `json:"cache_share,omitempty"`
	SubShare      *float64                `json:"sub_share,omitempty"`
	Hours         []int64                 `json:"hours"`
	Weekdays      []int64                 `json:"weekdays"`
	Daily         []WrappedDayPoint       `json:"daily"`
	ByModel       []WrappedModelRow       `json:"by_model"`
	ByHarness     []WrappedHarnessRow     `json:"by_harness"`
	ByEffort      []WrappedEffortRow      `json:"by_effort"`
	ByModelEffort []WrappedModelEffortRow `json:"by_model_effort"`
	TopTools      []WrappedToolRow        `json:"top_tools"`
	Latency       []WrappedLatencyRow     `json:"latency,omitempty"`
	Turns         *WrappedTurns           `json:"turns,omitempty"`
	LimitsValue   *LimitValueResponse     `json:"limits_value,omitempty"`
	LimitHits     []LimitHitSummary       `json:"limit_hits,omitempty"`
	AllTime       WrappedAllTime          `json:"all_time"`
}
