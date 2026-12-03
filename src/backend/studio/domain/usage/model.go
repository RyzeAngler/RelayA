// Package usage models observed provider consumption without invented quotas.
package usage

import "time"

type Counters struct{ Input, Cached, CacheWrite, Output, Reasoning int64 }
type Report struct {
	Counters
	Granularity              string
	ContextLimit             int64
	LastRequestContextTokens *int64
}
type ContextOccupancy struct {
	Status      string   `json:"status"`
	Tokens      *int64   `json:"tokens"`
	LimitTokens *int64   `json:"limit_tokens"`
	Percent     *float64 `json:"percent"`
}
type NormalizedUsage struct {
	UncachedInputTokens int64
	CachedInputTokens   int64
	CacheWriteTokens    int64
	OutputTokens        int64
	ReasoningTokens     int64
	TotalInputTokens    int64
	Granularity         string
	Context             ContextOccupancy
}
type ContextBreakdownItem struct {
	Category string `json:"category"`
	Tokens   *int64 `json:"tokens"`
}
type CapabilityUsageItem struct {
	ID                   string    `json:"id"`
	AgentType            string    `json:"agent_type"`
	RoomAgentID          string    `json:"room_agent_id"`
	CapabilityKind       string    `json:"capability_kind"`
	ServerOrNamespace    string    `json:"server_or_namespace"`
	Name                 string    `json:"name"`
	CallCount            int64     `json:"call_count"`
	DurationMS           int64     `json:"duration_ms"`
	EstimatedTokens      int64     `json:"estimated_tokens"`
	EstimatedTokensKnown bool      `json:"estimated_tokens_known"`
	CreatedAt            time.Time `json:"created_at"`
}
type QuotaPoolSnapshot struct {
	ID               string     `json:"id"`
	Provider         string     `json:"provider"`
	PoolName         string     `json:"pool_name"`
	RemainingPercent *float64   `json:"remaining_percent"`
	ResetAt          *time.Time `json:"reset_at"`
	Stale            bool       `json:"stale"`
	SourceNote       string     `json:"source_note"`
	ObservedAt       time.Time  `json:"observed_at"`
}
type Record struct {
	ID, ExecutionID, ProjectID, RoomID, RoomAgentID, MessageID, Provider, Model string
	Usage                                                                       NormalizedUsage
	LatencyMS, TTFTMS                                                           int64
	CreatedAt                                                                   time.Time
}
type Filter struct{ AgentType, ProjectID, RoomAgentID, Kind string }
type Aggregate struct {
	UncachedInputTokens, CachedInputTokens, CacheWriteTokens, OutputTokens, ReasoningTokens, Requests int64
	LatencyMS, TTFTMS                                                                                 *float64
	LastContextTokens                                                                                 *int64
	Granularity                                                                                       string
}
type AgentSummary struct {
	DisplayName         string                 `json:"display_name"`
	Installed           *bool                  `json:"installed,omitempty"`
	AgentType           string                 `json:"agent_type"`
	UncachedInputTokens int64                  `json:"uncached_input_tokens"`
	CachedInputTokens   int64                  `json:"cached_input_tokens"`
	CacheWriteTokens    int64                  `json:"cache_write_tokens"`
	OutputTokens        int64                  `json:"output_tokens"`
	ReasoningTokens     int64                  `json:"reasoning_tokens"`
	TotalInputTokens    int64                  `json:"total_input_tokens"`
	TotalTokens         int64                  `json:"total_tokens"`
	CacheHitRate        *float64               `json:"cache_hit_rate"`
	EstimatedCostUSD    *float64               `json:"estimated_cost_usd"`
	Requests            int64                  `json:"requests"`
	TTFTMS              *float64               `json:"ttft_ms"`
	LatencyMS           *float64               `json:"latency_ms"`
	TPS                 *float64               `json:"tps"`
	Context             ContextOccupancy       `json:"context"`
	Breakdown           []ContextBreakdownItem `json:"breakdown"`
	QuotaPools          []QuotaPoolSnapshot    `json:"quota_pools"`
	DataSource          string                 `json:"data_source"`
	UsageGranularity    string                 `json:"usage_granularity"`
	Diagnostic          string                 `json:"diagnostic"`
}
type Overview struct {
	Agents      []AgentSummary `json:"agents"`
	TotalTokens int64          `json:"total_tokens"`
	ObservedAt  time.Time      `json:"observed_at"`
}
