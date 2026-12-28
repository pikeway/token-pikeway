package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// TestNormalizeStreamUsageSharesCacheOnlyTailWithClient starts with empty usage
// and supplies cache counts in a later event. The canonical client event and
// internal accounting must retain identical reads and lifetime write totals.
func TestNormalizeStreamUsageSharesCacheOnlyTailWithClient(t *testing.T) {
	var usage protocol.TokenUsage
	frames := []string{
		`{"type":"message_start","message":{"usage":{"input_tokens":0,"output_tokens":0}}}`,
		`{"type":"message_delta","usage":{"prompt_cache_hit_tokens":60,"prompt_cache_miss_tokens":0,"cache_creation":{"ephemeral_5m_input_tokens":12,"ephemeral_1h_input_tokens":8}}}`,
		`{"type":"message_delta","usage":{"output_tokens":10}}`,
	}
	for _, raw := range frames {
		var event AnthropicStreamEvent
		require.NoError(t, json.Unmarshal([]byte(raw), &event))
		require.Equal(t, protocol.UsageValid, NormalizeStreamUsage([]byte(raw), &event, &usage))
		if event.Usage != nil {
			require.Equal(t, usage.InputTokens, event.Usage.InputTokens)
			require.Equal(t, usage.CacheReadInputTokens, event.Usage.CacheReadInputTokens)
			require.Equal(t, usage.CacheCreationInputTokens, event.Usage.CacheCreationInputTokens)
		}
	}
	require.Zero(t, usage.InputTokens)
	require.Equal(t, 60, usage.CacheReadInputTokens)
	require.Equal(t, 20, usage.CacheCreationInputTokens)
	require.Equal(t, 10, usage.OutputTokens)
}

// TestLateCacheCountsReduceRememberedPromptTotal sends the prompt total first
// and the cache counts in later events, through both usage readers.
func TestLateCacheCountsReduceRememberedPromptTotal(t *testing.T) {
	for _, tc := range []struct {
		name   string   // stream shape
		start  string   // usage of message_start
		deltas []string // usage of later events
		inputs []int    // uncached input after each event
	}{
		{"total then cache", `{"prompt_tokens":100}`, []string{`{"cache_read_input_tokens":40}`, `{"cache_creation_input_tokens":30}`, `{"output_tokens":2}`}, []int{60, 30, 30}},
		{"alias and lifetime", `{"input_tokens":100,"prompt_tokens":100}`, []string{`{"cached_tokens":25}`, `{"cache_creation":{"ephemeral_1h_input_tokens":30}}`}, []int{75, 45}},
		{"input beside cache", `{"prompt_tokens":100}`, []string{`{"input_tokens":55,"cache_read_input_tokens":40}`}, []int{55}},
		{"more cache than prompt", `{"prompt_tokens":100}`, []string{`{"cache_read_input_tokens":140}`}, []int{0}},
		{"no total", `{"input_tokens":80}`, []string{`{"cache_read_input_tokens":40}`}, []int{80}},
		{"miss count wins", `{"prompt_tokens":100,"prompt_cache_miss_tokens":40}`, []string{`{"cache_creation_input_tokens":30}`}, []int{40}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var direct, converted, forwarded protocol.TokenUsage
			observe := func(payload string) {
				ParseSSEUsagePassthrough(payload, &direct)
				var event AnthropicStreamEvent
				require.NoError(t, json.Unmarshal([]byte(payload), &event))
				NormalizeStreamUsage([]byte(payload), &event, &converted)
				var fields map[string]any
				require.NoError(t, json.Unmarshal([]byte(payload), &fields))
				MergeSSEUsagePatch(&forwarded, ExtractSSEUsagePatch(fields))
			}
			observe(`{"type":"message_start","message":{"usage":` + tc.start + `}}`)
			for i, delta := range tc.deltas {
				observe(`{"type":"message_delta","usage":` + delta + `}`)
				require.Equal(t, tc.inputs[i], direct.InputTokens, "direct %d", i)
				require.Equal(t, tc.inputs[i], converted.InputTokens, "converted %d", i)
				if tc.name != "alias and lifetime" && tc.name != "miss count wins" {
					// The forwarding reader gets aliases already renamed.
					require.Equal(t, tc.inputs[i], forwarded.InputTokens, "forwarded %d", i)
				}
			}
		})
	}
}
