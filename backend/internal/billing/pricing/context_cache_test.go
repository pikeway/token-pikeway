package pricing

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeminiCacheStoragePrice(t *testing.T) {
	for model, want := range map[string]float64{
		"gemini-3.1-pro-preview": 4.5e-6, "models/gemini-2.5-pro": 4.5e-6,
		"gemini-3.8-flash": 1e-6, "gemini-2.5-flash-lite": 1e-6,
		"gemini-embedding-001": 0, "claude-pro": 0, "": 0,
	} {
		require.InDelta(t, want, GeminiCacheStoragePrice(model), 1e-12, model)
	}
}
