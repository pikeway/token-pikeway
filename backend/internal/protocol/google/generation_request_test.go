package google

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGenerationSurfaceForHost(t *testing.T) {
	for host, want := range map[string]GenerationSurface{
		"generativelanguage.googleapis.com":      GeminiAPISurface,
		"GenerativeLanguage.googleapis.com:443":  GeminiAPISurface,
		"aiplatform.googleapis.com":              VertexSurface,
		"aiplatform.us.rep.googleapis.com":       VertexSurface,
		"us-central1-aiplatform.googleapis.com":  VertexSurface,
		"cloudcode-pa.googleapis.com":            "",
		"daily-cloudcode-pa.googleapis.com":      "",
		"relay.example.com":                      "",
		"aiplatform.googleapis.com.example.com":  "",
		"evil-generativelanguage.googleapis.com": "",
		"":                                       "",
	} {
		require.Equal(t, want, GenerationSurfaceForHost(host), host)
	}
}

func TestCacheWriteTurnedOff(t *testing.T) {
	for body, want := range map[string]bool{
		`{"cacheControl":{"mode":"OFF"}}`:                true,
		`{"cache_control":{"mode":"OFF"}}`:               true,
		`{"cacheControl":{"mode":"ON"}}`:                 false,
		`{"cacheControl":{}}`:                            false,
		`{"contents":[{"cacheControl":{"mode":"OFF"}}]}`: false,
		`{}`: false,
		``:   false,
	} {
		require.Equal(t, want, CacheWriteTurnedOff([]byte(body)), body)
	}
}
