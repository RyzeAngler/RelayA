package usage

import (
	"errors"
	"fmt"
)

type Normalizer interface {
	Normalize(Report, Counters) (NormalizedUsage, error)
}
type NormalizerRegistry struct{ values map[string]Normalizer }

func NewNormalizerRegistry(values map[string]Normalizer) (*NormalizerRegistry, error) {
	registered := make(map[string]Normalizer, len(values))
	for name, value := range values {
		if name == "" || value == nil {
			return nil, errors.New("usage normalizer and name are required")
		}
		registered[name] = value
	}
	return &NormalizerRegistry{values: registered}, nil
}
func (r *NormalizerRegistry) Normalize(provider string, report Report, previous Counters) (NormalizedUsage, error) {
	normalizer, ok := r.values[provider]
	if !ok {
		return NormalizedUsage{}, fmt.Errorf("no usage normalizer for %q", provider)
	}
	return normalizer.Normalize(report, previous)
}

type OpenAINormalizer struct{}
type DeepSeekNormalizer struct{}
type AnthropicNormalizer struct{}
type AntigravityNormalizer struct{}

func (OpenAINormalizer) Normalize(report Report, _ Counters) (NormalizedUsage, error) {
	return normalizeReport(report, false)
}
func (DeepSeekNormalizer) Normalize(report Report, _ Counters) (NormalizedUsage, error) {
	return normalizeReport(report, false)
}
func (AnthropicNormalizer) Normalize(report Report, _ Counters) (NormalizedUsage, error) {
	return normalizeReport(report, true)
}
func (AntigravityNormalizer) Normalize(report Report, previous Counters) (NormalizedUsage, error) {
	if report.Granularity != "session_cumulative" {
		return NormalizedUsage{}, errors.New("Antigravity accounting requires a cumulative result")
	}
	current := report.Counters
	if current.Input < previous.Input || current.Cached < previous.Cached || current.CacheWrite < previous.CacheWrite || current.Output < previous.Output || current.Reasoning < previous.Reasoning {
		return NormalizedUsage{}, errors.New("native session cumulative usage decreased")
	}
	report.Counters = Counters{Input: current.Input - previous.Input, Cached: current.Cached - previous.Cached, CacheWrite: current.CacheWrite - previous.CacheWrite, Output: current.Output - previous.Output, Reasoning: current.Reasoning - previous.Reasoning}
	report.Granularity = "session_delta"
	return normalizeReport(report, true)
}
func normalizeReport(report Report, exclusiveCache bool) (NormalizedUsage, error) {
	c := report.Counters
	if c.Input < 0 || c.Cached < 0 || c.CacheWrite < 0 || c.Output < 0 || c.Reasoning < 0 {
		return NormalizedUsage{}, errors.New("usage counters must be nonnegative")
	}
	input, uncached := c.Input, c.Input-c.Cached
	if exclusiveCache {
		input, uncached = c.Input+c.Cached+c.CacheWrite, c.Input
	}
	if uncached < 0 {
		return NormalizedUsage{}, errors.New("cached tokens exceed total input tokens")
	}
	context := ContextOccupancy{Status: "unknown"}
	if report.Granularity == "single_request" && report.ContextLimit > 0 {
		tokens := input
		if report.LastRequestContextTokens != nil {
			tokens = *report.LastRequestContextTokens
		}
		if tokens < 0 {
			return NormalizedUsage{}, errors.New("invalid request context token count")
		}
		percent := float64(tokens) * 100 / float64(report.ContextLimit)
		context = ContextOccupancy{Status: "exact", Tokens: &tokens, LimitTokens: &report.ContextLimit, Percent: &percent}
	}
	return NormalizedUsage{UncachedInputTokens: uncached, CachedInputTokens: c.Cached, CacheWriteTokens: c.CacheWrite, OutputTokens: c.Output, ReasoningTokens: c.Reasoning, TotalInputTokens: input, Granularity: report.Granularity, Context: context}, nil
}
func UnknownBreakdown() []ContextBreakdownItem {
	categories := []string{"system_prompt", "builtin_tools", "mcp_tools", "skills", "user_rules", "user_messages", "assistant_messages", "tool_results", "subagent_messages", "checkpoints"}
	result := make([]ContextBreakdownItem, 0, len(categories))
	for _, category := range categories {
		result = append(result, ContextBreakdownItem{Category: category})
	}
	return result
}
