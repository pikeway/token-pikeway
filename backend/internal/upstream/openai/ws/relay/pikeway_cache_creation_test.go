package openai_ws_v2

import "testing"

// pikeway_cache_creation_test.go checks compatible cache lifetimes through native WebSocket usage selection.

func TestPikewayRelaySparseCacheCreation(t *testing.T) {
	state := &relayState{}
	progress := []byte(`{"type":"response.in_progress","response":{"usage":{"input_tokens":100,"output_tokens":2,"cache_creation_input_tokens":20,"cache_creation":{"ephemeral_5m_input_tokens":12,"ephemeral_1h_input_tokens":8}}}}`)
	tail := []byte(`{"type":"response.completed","response":{"usage":{"output_tokens":7}}}`)
	parseUsageAndAccumulate(state, progress, "response.in_progress", nil)
	parseUsageAndAccumulate(state, tail, "response.completed", nil)
	got := finalizeRelayTurnUsage(state).PikewayForwardUsage()
	if got.InputTokens != 100 || got.OutputTokens != 7 || got.CacheCreationInputTokens != 20 || got.CacheCreation5mTokens != 12 || got.CacheCreation1hTokens != 8 {
		t.Fatalf("relay receipt = %+v", got)
	}
	if state.usage.CacheCreation1hTokens != 8 {
		t.Fatalf("session lifetime dropped: %+v", state.usage)
	}
}
