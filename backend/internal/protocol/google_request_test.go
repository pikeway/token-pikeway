package protocol

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGoogleSurfaceForHost(t *testing.T) {
	for host, want := range map[string]GoogleSurface{
		"generativelanguage.googleapis.com":      GoogleGeminiAPI,
		"GenerativeLanguage.googleapis.com:443":  GoogleGeminiAPI,
		"aiplatform.googleapis.com":              GoogleVertex,
		"aiplatform.us.rep.googleapis.com":       GoogleVertex,
		"us-central1-aiplatform.googleapis.com":  GoogleVertex,
		"cloudcode-pa.googleapis.com":            "",
		"daily-cloudcode-pa.googleapis.com":      "",
		"relay.example.com":                      "",
		"aiplatform.googleapis.com.example.com":  "",
		"evil-generativelanguage.googleapis.com": "",
		"":                                       "",
	} {
		require.Equal(t, want, GoogleSurfaceForHost(host), host)
	}
}

func TestGoogleCacheWriteOff(t *testing.T) {
	for body, want := range map[string]bool{
		`{"cacheControl":{"mode":"OFF"}}`:                true,
		`{"cache_control":{"mode":"OFF"}}`:               true,
		`{"cacheControl":{"mode":"ON"}}`:                 false,
		`{"cacheControl":{}}`:                            false,
		`{"contents":[{"cacheControl":{"mode":"OFF"}}]}`: false,
		`{}`: false,
		``:   false,
	} {
		require.Equal(t, want, GoogleCacheWriteOff([]byte(body)), body)
	}
}
