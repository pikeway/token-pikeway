package responses

import (
	"testing"

	"github.com/TokenFlux/TokenRouter/internal/protocol/openai"
)

// pikeway_usage_scenario_test.go covers usage.go projection and the shared OpenAI sparse accumulator.

func TestPikewayResponsesSparseLifetimeUsage(t *testing.T) {
	for _, aggregate := range []string{"", `,"cache_creation_input_tokens":0`, `,"cache_creation_input_tokens":20`} {
		var acc openai.UsageAccumulator
		raw := []byte(`{"type":"response.in_progress","response":{"usage":{"input_tokens":100,"output_tokens":2,"input_tokens_details":{"cached_tokens":10},"cache_creation":{"ephemeral_5m_input_tokens":12,"ephemeral_1h_input_tokens":8}` + aggregate + `}}}`)
		first, _, err := observeResponsesStreamUsage(&acc, nil, raw, raw, false)
		if err != nil {
			t.Fatal(err)
		}
		tail := []byte(`{"type":"response.completed","response":{"usage":{"output_tokens":7}}}`)
		got, _, err := observeResponsesStreamUsage(&acc, first, tail, tail, true)
		if err != nil {
			t.Fatal(err)
		}
		if got.Input != 70 || got.CacheWrite != 20 || got.CacheRead != 10 || got.Output != 7 || got.CacheWrite5m == nil || *got.CacheWrite5m != 12 || got.CacheWrite1h == nil || *got.CacheWrite1h != 8 {
			t.Fatalf("sparse usage: %+v", got)
		}
		if total := encodeResponsesUsage(got).InputTokens; total != 100 {
			t.Fatalf("input counted twice: %d", total)
		}
		noUsage := []byte(`{"type":"response.completed","response":{}}`)
		last, _, err := observeResponsesStreamUsage(&acc, got, noUsage, noUsage, true)
		if err != nil || last.CacheWrite1h == nil || *last.CacheWrite1h != 8 {
			t.Fatalf("missing terminal usage: %+v, %v", last, err)
		}
	}
}
