package completion

import "testing"

// pikeway_inclusive_usage_test.go checks lifetime preservation and one-time inclusive input splitting.

func TestPikewayInclusiveUsageLifetimes(t *testing.T) {
	for _, aggregate := range []int{0, 20, 15} {
		result := &Result{Usage: TokenUsage{InputTokens: 100, CacheReadInputTokens: 10, CacheCreationInputTokens: aggregate, CacheCreation5mTokens: 12, CacheCreation1hTokens: 8}}
		got := pikewayInclusiveUsageTokens(result)
		write := aggregate
		if write == 0 {
			write = 20
		}
		if got.InputTokens != 90-write || got.CacheCreation5mTokens != 12 || got.CacheCreation1hTokens != 8 {
			t.Fatalf("projection = %+v", got)
		}
	}
}
