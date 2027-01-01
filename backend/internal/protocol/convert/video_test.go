package convert

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// video_test.go covers video input across protocols.

// TestVideoInputIsConvertedOrRefused carries a video where the upstream protocol has
// a part for it and refuses the request elsewhere, so it is never silently dropped.
func TestVideoInputIsConvertedOrRefused(t *testing.T) {
	const (
		chat      = protocol.ProtocolOpenAIChatCompletions
		responses = protocol.ProtocolOpenAIResponses
		messages  = protocol.ProtocolAnthropicMessages
		gemini    = protocol.ProtocolGeminiGenerateContent
	)
	bodies := map[protocol.ProtocolID]string{
		chat:      `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"what?"},{"type":"video_url","video_url":{"url":"https://example.com/a.mp4","fps":2}}]}]}`,
		responses: `{"model":"m","input":[{"role":"user","content":[{"type":"input_text","text":"what?"},{"type":"input_video","video_url":"data:video/webm;base64,AAAA"}]}]}`,
		gemini:    `{"contents":[{"role":"user","parts":[{"text":"what?"},{"inlineData":{"mimeType":"video/mp4","data":"AAAA"}}]}]}`,
	}
	for _, tc := range []struct {
		client, upstream protocol.ProtocolID
		path, want       string
	}{
		{chat, gemini, "contents.0.parts.1.fileData.fileUri", "https://example.com/a.mp4"},
		{responses, gemini, "contents.0.parts.1.inlineData.mimeType", "video/webm"},
		{responses, chat, "messages.0.content.1.video_url.url", "data:video/webm;base64,AAAA"},
		{gemini, chat, "messages.0.content.1.video_url.url", "data:video/mp4;base64,AAAA"},
		{client: chat, upstream: responses},
		{client: chat, upstream: messages},
		{client: responses, upstream: messages},
		{client: gemini, upstream: responses},
		{client: gemini, upstream: messages},
	} {
		exchange, err := NewExchange([]byte(bodies[tc.client]), Options{Route: Route{Client: tc.client, Upstream: tc.upstream}, ClientModel: "m"})
		if tc.path == "" {
			require.ErrorContains(t, err, "video input is not supported", "%s to %s", tc.client, tc.upstream)
			continue
		}
		require.NoError(t, err)
		out, err := exchange.UpstreamRequest()
		require.NoError(t, err)
		require.Equal(t, tc.want, gjson.GetBytes(out, tc.path).String(), string(out))
	}

	// A video in a tool result counts as well.
	_, err := NewExchange([]byte(`{"model":"m","input":[{"type":"function_call","call_id":"c","name":"f","arguments":"{}"},
		{"type":"function_call_output","call_id":"c","output":[{"type":"input_video","video_url":"https://example.com/a.mp4"}]}]}`),
		Options{Route: Route{Client: responses, Upstream: messages}, ClientModel: "m"})
	require.ErrorContains(t, err, "video input is not supported")
}
