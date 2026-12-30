package openai

import (
	"testing"

	"github.com/tidwall/gjson"
)

// pikeway_cache_creation_test.go checks compatible cache lifetime accumulation using neutral usage receipts.

func TestPikewayCacheCreationSparseAndZero(t *testing.T) {
	var acc UsageAccumulator
	acc.Observe([]byte(`{"input_tokens":100,"output_tokens":2,"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_5m_input_tokens":12,"ephemeral_1h_input_tokens":8}}`))
	acc.Observe([]byte(`{"output_tokens":7}`))
	got := acc.ForwardUsage()
	if got.InputTokens != 100 || got.OutputTokens != 7 || got.CacheCreation5mTokens != 12 || got.CacheCreation1hTokens != 8 || acc.Snapshot().CacheCreationInputTokens != 20 {
		t.Fatalf("sparse snapshot = %+v, typed=%+v", got, acc.Snapshot())
	}
	acc.Observe([]byte(`{"cache_creation":{"ephemeral_1h_input_tokens":9}}`))
	if got := acc.ForwardUsage(); got.CacheCreation5mTokens != 12 || got.CacheCreation1hTokens != 9 {
		t.Fatalf("partial detail = %+v", got)
	}
	acc.Observe([]byte(`{"input_tokens":0,"output_tokens":0}`))
	if got := acc.ForwardUsage(); got.PikewayCacheCreationUsage.HasDetails() {
		t.Fatalf("zero did not clear: %+v", got)
	}
}

func TestPikewayCacheCreationNativeTerminalAndAdd(t *testing.T) {
	var got ForwardUsage
	ObserveSSEUsage([]byte(`{"type":"response.in_progress","usage":{"input_tokens":100,"output_tokens":2,"cache_creation_input_tokens":20,"cache_creation":{"ephemeral_5m_input_tokens":12,"ephemeral_1h_input_tokens":8}}}`), &got)
	ObserveSSEUsage([]byte(`{"type":"response.completed","response":{"usage":{"output_tokens":7}}}`), &got)
	if got.InputTokens != 100 || got.CacheCreationInputTokens != 20 || got.CacheCreation1hTokens != 8 {
		t.Fatalf("native sparse = %+v", got)
	}
	var sum ForwardUsage
	AddForwardUsage(&sum, got)
	AddForwardUsage(&sum, got)
	if sum.CacheCreationInputTokens != 40 || sum.CacheCreation5mTokens != 24 || sum.CacheCreation1hTokens != 16 {
		t.Fatalf("add = %+v", sum)
	}
	if evidence := got.ImageTokenUsage(); evidence.CacheCreation5mTokens != 12 || evidence.CacheCreation1hTokens != 8 {
		t.Fatalf("evidence = %+v", evidence)
	}
}

func TestPikewayCacheCreationFamilyAndInvalidCounts(t *testing.T) {
	got := ReadPikewayCacheCreation(gjson.Parse(`{"cache_creation":{"ephemeral_5m_input_tokens":3,"ephemeral_1h_input_tokens":7}}`))
	if got.EffectiveTotal(0, nil) != 10 || got.EffectiveTotal(6, nil) != 6 || got.EffectiveTotal(0, &CacheWriteTokensDetails{Tokens30m: 2, Tokens12h: 4}) != 6 {
		t.Fatal("aggregate or family counted twice")
	}
	invalid := ReadPikewayCacheCreation(gjson.Parse(`{"cache_creation":{"ephemeral_5m_input_tokens":1.5,"ephemeral_1h_input_tokens":"7"}}`))
	if invalid.HasDetails() {
		t.Fatalf("invalid counts accepted: %+v", invalid)
	}
}
