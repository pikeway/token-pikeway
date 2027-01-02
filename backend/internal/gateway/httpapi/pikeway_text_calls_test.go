package httpapi

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/gateway/traffichook"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

const writtenRead = `<tool_call>{"name":"read","arguments":{}}</tool_call>`

func offeringRequest() HookedRequest {
	return HookedRequest{Protocol: protocol.ProtocolOpenAIChatCompletions, Operation: traffichook.OperationGenerate, Key: hookedKey(), Body: []byte(`{"model":"m","stream":true,"tools":[{"type":"function","function":{"name":"read"}}],"messages":[]}`)}
}

// TestPikewayTextCalls_HeldBytesCountAsWritten keeps the handler from switching
// providers while the client has not seen anything yet.
func TestPikewayTextCalls_HeldBytesCountAsWritten(t *testing.T) {
	recorder := loopGuarded(offeringRequest(), func(c *gin.Context) {
		require.False(t, c.Writer.Written())
		require.NoError(t, streamReply(c, chatChunk(writtenRead)))
		require.True(t, c.Writer.Written())
		require.Positive(t, c.Writer.Size())
		before := c.Writer.Size()
		require.NoError(t, streamReply(c, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
		require.Greater(t, c.Writer.Size(), before)
	})
	require.Contains(t, recorder.Body.String(), `"name":"read"`)
	require.True(t, strings.HasSuffix(recorder.Body.String(), "data: [DONE]\n\n"))
}

func TestPikewayTextCalls_UnfinishedStreamLosesNothing(t *testing.T) {
	recorder := loopGuarded(offeringRequest(), func(c *gin.Context) {
		require.NoError(t, streamReply(c, chatChunk("ok "+writtenRead)+"data: {\"cut\""))
	})
	body := recorder.Body.String()
	require.Contains(t, body, "ok ")
	require.Contains(t, body, "tool_call")
	require.NotContains(t, body, `"tool_calls"`)
	require.True(t, strings.HasSuffix(body, "data: {\"cut\""))
}

func TestPikewayTextCalls_ErrorFollowsHeldText(t *testing.T) {
	recorder := loopGuarded(offeringRequest(), func(c *gin.Context) {
		require.NoError(t, streamReply(c, chatChunk(writtenRead), "event: error\ndata: {\"error\":{\"message\":\"gone\"}}\n\n"))
	})
	body := recorder.Body.String()
	require.Less(t, strings.Index(body, "tool_call"), strings.Index(body, "gone"))
	require.NotContains(t, body, `"tool_calls"`)
}

// TestPikewayTextCalls_Heartbeat lets a client wait for a long held call.
func TestPikewayTextCalls_Heartbeat(t *testing.T) {
	for source, want := range map[protocol.ProtocolID]string{
		protocol.ProtocolOpenAIChatCompletions: ": keepalive\n\n",
		protocol.ProtocolAnthropicMessages:     "event: ping\ndata: {\"type\":\"ping\"}\n\n",
	} {
		t.Run(string(source), func(t *testing.T) {
			in := offeringRequest()
			frame := chatChunk(writtenRead)
			if source == protocol.ProtocolAnthropicMessages {
				in.Protocol, in.Body = source, []byte(`{"model":"m","stream":true,"tools":[{"name":"read"}]}`)
				frame = "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
					fmt.Sprintf("data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":%q}}\n\n", writtenRead)
			}
			var calls pikewayTextCalls
			calls.arm(in)
			loopGuarded(offeringRequest(), func(c *gin.Context) {
				c.Header("Content-Type", "text/event-stream")
				require.True(t, calls.active(c.Writer))
				require.Empty(t, calls.rewrite(c.Writer, []byte(frame)))
				calls.heard = time.Now().Add(-heldHeartbeat)
				require.Equal(t, want, string(calls.rewrite(c.Writer, []byte(frame[strings.LastIndex(strings.TrimSpace(frame), "data:"):]))))
				require.Empty(t, calls.rewrite(c.Writer, []byte(frame[strings.LastIndex(strings.TrimSpace(frame), "data:"):])))
			})
		})
	}
}
