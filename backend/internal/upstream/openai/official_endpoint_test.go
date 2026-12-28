package openai

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestIsOfficialAPIEndpoint accepts the platform host and rejects lookalikes.
func TestIsOfficialAPIEndpoint(t *testing.T) {
	for raw, want := range map[string]bool{
		"":                                     true,
		"https://api.openai.com":               true,
		"https://API.openai.com:443/v1/":       true,
		"http://api.openai.com/v1":             false,
		"https://api.openai.com.example/v1":    false,
		"https://relay.example/api.openai.com": false,
		"https://api.openai.com@relay.example": false,
	} {
		require.Equal(t, want, IsOfficialAPIEndpoint(raw), raw)
	}
}
