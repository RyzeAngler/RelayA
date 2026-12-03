package usage_test

import (
	"encoding/json"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

func TestParseReportReadsOfficialProviderEnvelopeShapes(t *testing.T) {
	for _, test := range []struct {
		name, raw                    string
		input, cached, write, output int64
	}{
		{"OpenAI", `{"usage":{"input_tokens":100000,"input_tokens_details":{"cached_tokens":80000},"output_tokens":300}}`, 100000, 80000, 0, 300},
		{"Antigravity result", `{"result":{"usage":{"prompt_tokens":9200,"cached_input_tokens":1000,"completion_tokens":50}}}`, 9200, 1000, 0, 50},
		{"DeepSeek SDK", `{"jsonrpc":"2.0","method":"session.event","params":{"event":{"data":{"usage":{"inputTokens":100000,"cachedInputTokens":80000,"outputTokens":300}}}}}`, 100000, 80000, 0, 300},
		{"DeepSeek hit plus miss", `{"usage":{"prompt_cache_miss_tokens":20000,"prompt_cache_hit_tokens":80000,"completion_tokens":300}}`, 100000, 80000, 0, 300},
		{"Anthropic", `{"usage":{"input_tokens":20000,"cache_read_input_tokens":80000,"cache_creation_input_tokens":10000,"output_tokens":300}}`, 20000, 80000, 10000, 300},
		{"cache details without cache counter", `{"usage":{"input_tokens":100000,"cached_input_tokens":80000,"input_tokens_details":{"audio_tokens":10},"output_tokens":300}}`, 100000, 80000, 0, 300},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := usage.ParseReport(json.RawMessage(test.raw), "single_request")
			if err != nil {
				t.Fatal(err)
			}
			if got.Input != test.input || got.Cached != test.cached || got.CacheWrite != test.write || got.Output != test.output {
				t.Fatalf("parsed counters = %+v", got.Counters)
			}
		})
	}
}

func TestParseReportRejectsMissingFractionalNegativeAndTrailingCounters(t *testing.T) {
	for _, raw := range []string{`not JSON`, `{}`, `{"usage":{"input_tokens":1.5}}`, `{"usage":{"input_tokens":-1}}`, `{"usage":{"input_tokens":"100"}}`, `{"usage":{"input_tokens":9223372036854775808}}`, `{"usage":{"input_tokens":100}} {}`} {
		if _, err := usage.ParseReport(json.RawMessage(raw), "single_request"); err == nil {
			t.Fatalf("accepted malformed or untrustworthy counters: %s", raw)
		}
	}
}
