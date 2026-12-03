package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

func ParseReport(raw json.RawMessage, granularity string) (Report, error) {
	payload, err := reportPayload(raw)
	if err != nil {
		return Report{}, err
	}
	input, cached, write, hasInput, err := inputCounters(payload)
	if err != nil {
		return Report{}, err
	}
	output, hasOutput, err := counter(payload, "output_tokens", "completion_tokens", "outputTokens")
	if err != nil {
		return Report{}, err
	}
	reasoning, _, err := counter(payload, "reasoning_tokens", "reasoning_output_tokens", "thinking_tokens", "reasoningTokens", "reasoningOutputTokens")
	if err != nil {
		return Report{}, err
	}
	reasoning, err = detailCounter(payload, "output_tokens_details", "reasoning_tokens", reasoning)
	if err != nil {
		return Report{}, err
	}
	if !hasInput && !hasOutput {
		return Report{}, errors.New("provider usage event contains no recognized token counters")
	}
	return Report{Counters: Counters{Input: input, Cached: cached, CacheWrite: write, Output: output, Reasoning: reasoning}, Granularity: granularity}, nil
}

func reportPayload(raw json.RawMessage) (map[string]any, error) {
	if !json.Valid(raw) {
		return nil, errors.New("usage event must contain one valid JSON value")
	}
	var envelope map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&envelope); err != nil {
		return nil, fmt.Errorf("decode usage event: %w", err)
	}
	payload := object(envelope["usage"])
	if payload == nil {
		payload = object(object(envelope["result"])["usage"])
	}
	if payload == nil {
		payload = object(object(object(object(envelope["params"])["event"])["data"])["usage"])
	}
	if payload == nil {
		payload = envelope
	}
	return payload, nil
}

func inputCounters(payload map[string]any) (input, cached, write int64, hasInput bool, err error) {
	input, hasInput, err = counter(payload, "input_tokens", "prompt_tokens", "inputTokens", "promptTokens")
	if err != nil {
		return
	}
	cached, _, err = counter(payload, "cached_input_tokens", "cache_read_input_tokens", "cache_read_tokens", "prompt_cache_hit_tokens", "cacheReadTokens", "cachedInputTokens")
	if err != nil {
		return
	}
	for _, field := range []string{"input_tokens_details", "prompt_tokens_details"} {
		cached, err = detailCounter(payload, field, "cached_tokens", cached)
		if err != nil {
			return
		}
	}
	if !hasInput {
		miss, ok, parseErr := counter(payload, "prompt_cache_miss_tokens")
		if parseErr != nil {
			err = parseErr
			return
		}
		if ok {
			input, hasInput = miss+cached, true
		}
	}
	write, _, err = counter(payload, "cache_write_tokens", "cache_creation_input_tokens", "cache_write_input_tokens", "cacheWriteTokens", "cacheWriteInputTokens")
	return
}

func detailCounter(payload map[string]any, detailsField, counterField string, current int64) (int64, error) {
	value, found, err := counter(object(payload[detailsField]), counterField)
	if err != nil {
		return 0, err
	}
	if found {
		return value, nil
	}
	return current, nil
}
func counter(values map[string]any, names ...string) (int64, bool, error) {
	for _, name := range names {
		value, ok := values[name]
		if !ok || value == nil {
			continue
		}
		number, ok := value.(json.Number)
		if !ok {
			return 0, false, fmt.Errorf("usage %s must be an integer", name)
		}
		count, err := number.Int64()
		if err != nil || count < 0 {
			return 0, false, fmt.Errorf("invalid usage count %s: %v", name, value)
		}
		return count, true, nil
	}
	return 0, false, nil
}
func object(value any) map[string]any { result, _ := value.(map[string]any); return result }
