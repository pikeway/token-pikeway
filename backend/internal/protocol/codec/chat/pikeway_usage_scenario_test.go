package chat

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/TokenFlux/TokenRouter/internal/protocol/openai"
)

// pikeway_usage_scenario_test.go covers usage.go projection and the shared OpenAI sparse accumulator.

func TestPikewayChatSparseLifetimeUsage(t *testing.T) {
	for _, aggregate := range []string{"", `,"cache_creation_input_tokens":0`, `,"cache_creation_input_tokens":20`} {
		var acc openai.UsageAccumulator
		raw := jsontext.Value(`{"prompt_tokens":100,"completion_tokens":2,"prompt_tokens_details":{"cached_tokens":10},"cache_creation":{"ephemeral_5m_input_tokens":12,"ephemeral_1h_input_tokens":8}` + aggregate + `}`)
		first, _, err := observeStreamUsage(&acc, nil, []byte(`{"usage":`+string(raw)+`}`), raw)
		if err != nil {
			t.Fatal(err)
		}
		tail := jsontext.Value(`{"completion_tokens":7}`)
		got, _, err := observeStreamUsage(&acc, first, []byte(`{"usage":`+string(tail)+`}`), tail)
		if err != nil {
			t.Fatal(err)
		}
		if got.Input != 70 || got.CacheWrite != 20 || got.CacheRead != 10 || got.Output != 7 || got.CacheWrite5m == nil || *got.CacheWrite5m != 12 || got.CacheWrite1h == nil || *got.CacheWrite1h != 8 {
			t.Fatalf("sparse usage: %+v", got)
		}
		if total := encodeChatUsage(got).PromptTokens; total != 100 {
			t.Fatalf("input counted twice: %d", total)
		}
	}
}
