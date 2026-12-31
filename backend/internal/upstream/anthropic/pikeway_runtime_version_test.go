package anthropic

import (
	"context"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// pikeway_runtime_version_test.go publishes a new version while real builders prepare a request.

func TestPikewayRuntimeVersionDoesNotMutateDefaultsAndKeepsRequestConsistent(t *testing.T) {
	startupUA := DefaultHeaders["User-Agent"]
	startupFingerprint := DefaultFingerprint.UserAgent
	var version atomic.Pointer[string]
	first, next := "2.1.400", "2.1.401"
	version.Store(&first)
	SetPikewayCLIVersionResolver(func() string { return *version.Load() })
	t.Cleanup(func() { SetPikewayCLIVersionResolver(nil) })
	for _, counting := range []bool{false, true} {
		version.Store(&first)
		body := []byte(`{"model":"test-model","max_tokens":32,"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.81.000; cc_entrypoint=cli;"}],"messages":[{"role":"user","content":"Unicode 天气"}]}`)
		options := RequestOptions{
			URL:            func() (string, error) { return "https://api.anthropic.com/v1/messages", nil },
			FastMode:       func(_ context.Context, b []byte, h http.Header) ([]byte, http.Header, error) { return b, h, nil },
			FilterSet:      func(context.Context) map[string]struct{} { version.Store(&next); return nil },
			BetaOverride:   func() (string, bool) { return "", false },
			ApplyOverrides: func(http.Header) {},
		}
		var req *http.Request
		var wire []byte
		var err error
		if counting {
			req, wire, err = BuildCountTokensRequest(t.Context(), body, "fixture-token", "oauth", "test-model", true, options)
		} else {
			req, wire, err = BuildRequest(t.Context(), body, "fixture-token", "oauth", "test-model", false, true, options)
		}
		require.NoError(t, err)
		require.Contains(t, GetHeaderRaw(req.Header, "User-Agent"), next)
		require.Contains(t, gjson.GetBytes(wire, "system.0.text").String(), "cc_version="+next+".")
		actual, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.NoError(t, req.Body.Close())
		require.Equal(t, wire, actual)
		require.Equal(t, startupUA, DefaultHeaders["User-Agent"])
		require.Equal(t, startupFingerprint, DefaultFingerprint.UserAgent)
	}
}
