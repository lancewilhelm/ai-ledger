package store

import (
	"context"
	"time"

	"github.com/lancewilhelm/ai-ledger/internal/protocol"
)

// QueryFilter scopes analytics and session queries.
type QueryFilter struct {
	From    *time.Time
	To      *time.Time
	Device  string
	Harness string
	Model   string
	Project string
	Query   string
}

// SessionListParams controls pagination and sorting for /api/sessions.
type SessionListParams struct {
	Filter QueryFilter
	Sort   string // started_at, cost, tokens, messages
	Order  string // desc, asc
	Limit  int
	Offset int

	// PrimaryModelOnly restricts a model filter to sessions whose main model matches.
	// By default a session matches when it used the model at any point.
	PrimaryModelOnly bool
}

// ParsedFileBundle holds all normalized records extracted from a single raw archived file.
type ParsedFileBundle struct {
	Sessions      []protocol.SessionSummary
	Messages      []protocol.MessageRecord
	ToolCalls     []protocol.ToolCallRecord
	Usage         []protocol.UsageEventRecord
	RateLimits    []protocol.RateLimitSnapshot
	LimitReadings []protocol.LimitReadingRecord
	LimitEvents   []protocol.LimitEventRecord
	T3Links       []protocol.T3ThreadLink
}

// AnalyticsUsageRow is a lightweight projection of usage_events joined with sessions
// used by the Wrapped and subscription-value analytics engines.
type AnalyticsUsageRow struct {
	ID                 string
	SessionID          string
	DeviceID           string
	Harness            string
	Model              string
	Effort             string
	ServiceTier        string
	IsSidechain        bool
	Timestamp          time.Time
	InputTokens        int64
	CachedInputTokens  int64
	CacheWrite5mTokens int64
	CacheWrite1hTokens int64
	OutputTokens       int64
	ReasoningTokens    int64
	EstimatedCostUSD   float64
	WaitMs             int64
	TTFTMs             int64
	ThinkMs            int64
}

// AnalyticsTurnInput holds ordered message timestamps for computing turn durations.
type AnalyticsTurnInput struct {
	SessionID string
	Role      string
	Model     string
	Timestamp time.Time
}

// AnalyticsTurnRecord holds a precomputed turn duration from session_turns.
type AnalyticsTurnRecord struct {
	SessionID  string
	StartedAt  time.Time
	DurationMs int64
	Model      string
}

// AnalyticsAllTime holds unfiltered lifetime totals for Wrapped comparisons.
type AnalyticsAllTime struct {
	First    *time.Time
	Last     *time.Time
	Events   int64
	Sessions int64
	Tokens   int64
	Cost     float64
}

// Store defines the persistence boundary so SQLite can later be swapped for Postgres
// without changing the ingest pipeline, parsers, or HTTP API.
type Store interface {
	Close() error

	// Devices & Auth
	CreateDevice(ctx context.Context, name, hostname, osName, arch, tokenHash string) (*protocol.DeviceInfo, error)
	AuthenticateDevice(ctx context.Context, tokenHash string) (*protocol.DeviceInfo, error)
	TouchDevice(ctx context.Context, deviceID, hostname, osName, arch string) error
	RevokeDevice(ctx context.Context, deviceID string) error
	ListDevices(ctx context.Context) ([]protocol.DeviceInfo, error)

	// Raw Files
	GetRawFileByKey(ctx context.Context, deviceID, source, relPath string) (*protocol.RawFileRecord, error)
	GetRawFileByID(ctx context.Context, fileID string) (*protocol.RawFileRecord, error)
	UpsertRawFile(ctx context.Context, rec *protocol.RawFileRecord) error
	MarkRawFileParseError(ctx context.Context, fileID, errMsg string) error
	ListRawFiles(ctx context.Context, deviceID, source, status string, limit, offset int) ([]protocol.RawFileRecord, int64, error)
	ListAllRawFiles(ctx context.Context) ([]protocol.RawFileRecord, error)

	// Parsed Data Persistence
	ReplaceFileParsedData(ctx context.Context, fileID string, bundle *ParsedFileBundle) error

	// Analytics & Dashboard Queries
	GetOverview(ctx context.Context, f QueryFilter) (*protocol.OverviewResponse, error)
	// tzOffsetMin is the caller's UTC offset in minutes (east positive). Day and
	// week buckets are computed in that local time; hour buckets stay in UTC.
	GetTimeseries(ctx context.Context, f QueryFilter, bucket, groupBy string, tzOffsetMin int) ([]protocol.TimeseriesPoint, error)
	GetBreakdown(ctx context.Context, f QueryFilter, by string) ([]protocol.BreakdownRow, error)
	ListSessions(ctx context.Context, params SessionListParams) ([]protocol.SessionSummary, int64, error)
	GetSessionDetail(ctx context.Context, sessionID string) (*protocol.SessionDetail, error)
	SearchMessages(ctx context.Context, f QueryFilter, limit, offset int) ([]protocol.SearchHit, error)
	GetFilterOptions(ctx context.Context) (*protocol.FilterOptions, error)

	// Pricing Overrides & Cost Recalculation
	ListPricingOverrides(ctx context.Context) ([]protocol.PricingOverrideRecord, error)
	UpsertPricingOverride(ctx context.Context, rec protocol.PricingOverrideRecord) (*protocol.PricingOverrideRecord, error)
	DeletePricingOverride(ctx context.Context, model string) error
	ListObservedModels(ctx context.Context) ([]protocol.ObservedModelUsage, error)
	RecalculateCosts(ctx context.Context, estimateFn func(harness, model, serviceTier string, input, cachedRead, cacheWrite5m, cacheWrite1h, output int64, currentCost float64) (float64, bool)) (updatedEvents int64, updatedSessions int64, err error)

	// Energy estimation factors. GetEnergySettings returns the defaults, and false, until some are saved.
	GetEnergySettings(ctx context.Context) (settings protocol.EnergySettings, customized bool, err error)
	SaveEnergySettings(ctx context.Context, settings protocol.EnergySettings) error
	ResetEnergySettings(ctx context.Context) error

	// Wrapped & Limit Analytics Queries
	ListUsageEventsForAnalytics(ctx context.Context, f QueryFilter) ([]AnalyticsUsageRow, error)
	GetLatestUsageTimestamp(ctx context.Context, f QueryFilter) (*time.Time, error)
	GetEarliestLimitReadingTimestamp(ctx context.Context, to *time.Time) (*time.Time, error)
	GetAllTimeTotals(ctx context.Context) (AnalyticsAllTime, error)
	ListTopTools(ctx context.Context, f QueryFilter, limit int) ([]protocol.WrappedToolRow, error)
	ListTurnInputs(ctx context.Context, f QueryFilter) ([]AnalyticsTurnInput, error)
	ListSessionTurns(ctx context.Context, f QueryFilter) ([]AnalyticsTurnRecord, error)
	ListLimitReadings(ctx context.Context, from, to *time.Time) ([]protocol.LimitReadingRecord, error)
	ListLimitEvents(ctx context.Context, from, to *time.Time) ([]protocol.LimitEventRecord, error)
}
