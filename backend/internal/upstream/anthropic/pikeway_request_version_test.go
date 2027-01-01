package anthropic

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// pikeway_request_version_test.go checks actual Messages/count builders after final UA overrides.

func TestPikewayFinalRequestVersionMatchesWireAndReplay(t *testing.T) {
	for _, counting := range []bool{false, true} {
		for _, mimic := range []bool{false, true} {
			body := []byte(`{"model":"test-model","max_tokens":32,"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.81.000; cc_entrypoint=cli;"}],"messages":[{"role":"user","content":"这是一个用于验证中文指纹计算的测试消息，请保持一致。"}]}`)
			captured := false
			options := RequestOptions{
				URL:            func() (string, error) { return "https://api.anthropic.com/v1/messages", nil },
				FastMode:       func(_ context.Context, b []byte, h http.Header) ([]byte, http.Header, error) { return b, h, nil },
				FilterSet:      func(context.Context) map[string]struct{} { return nil },
				BetaOverride:   func() (string, bool) { return "", false },
				ApplyOverrides: func(h http.Header) { SetHeaderRaw(h, "User-Agent", "claude-cli/2.1.283 (external, cli)") },
				Capture: func(req *http.Request, wire []byte) {
					captured = true
					require.Equal(t, "claude-cli/2.1.283 (external, cli)", GetHeaderRaw(req.Header, "User-Agent"))
					require.Contains(t, gjson.GetBytes(wire, "system.0.text").String(), "cc_version=2.1.283.c7e;")
				},
			}
			var req *http.Request
			var wire []byte
			var err error
			if counting {
				req, wire, err = BuildCountTokensRequest(t.Context(), body, "fixture-token", "oauth", "test-model", mimic, options)
			} else {
				req, wire, err = BuildRequest(t.Context(), body, "fixture-token", "oauth", "test-model", false, mimic, options)
			}
			require.NoError(t, err)
			require.True(t, captured)
			sent, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.NoError(t, req.Body.Close())
			require.Equal(t, wire, sent)
			require.Equal(t, int64(len(wire)), req.ContentLength)
			replay, err := req.GetBody()
			require.NoError(t, err)
			replayed, err := io.ReadAll(replay)
			require.NoError(t, err)
			require.NoError(t, replay.Close())
			require.Equal(t, wire, replayed)
			if mimic {
				require.Equal(t, "这是一个用于验证中文指纹计算的测试消息，请保持一致。", ClaudeCloakFirstUserMessageText(wire))
			} else {
				require.Equal(t, gjson.GetBytes(body, "messages").Raw, gjson.GetBytes(wire, "messages").Raw)
			}
		}
	}
}
