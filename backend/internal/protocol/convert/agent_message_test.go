package convert

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// TestAgentMessageBecomesUserMessage converts a Codex sub-agent request to both
// stateless protocols and expects its task as an ordinary user message, while a
// Responses upstream receives the original item.
func TestAgentMessageBecomesUserMessage(t *testing.T) {
	body := []byte(`{"model":"m","input":[
		{"type":"message","role":"assistant","content":[{"type":"output_text","text":"before"}]},
		{"type":"agent_message","author":"/root","recipient":"/root/a","content":[{"type":"input_text","text":"Task: "},{"type":"encrypted_content","encrypted_content":"count files"}]},
		{"type":"message","role":"assistant","content":[{"type":"output_text","text":"after"}]},
		{"type":"message","role":"user","content":"go"}]}`)
	encode := func(upstream protocol.ProtocolID, tools ir.ToolSupport) string {
		x, err := NewExchange(body, Options{Route: Route{Client: protocol.ProtocolOpenAIResponses, Upstream: upstream, Dialect: ir.Dialect{Tools: tools}}})
		require.NoError(t, err)
		out, err := x.UpstreamRequest()
		require.NoError(t, err)
		return string(out)
	}
	for _, upstream := range []protocol.ProtocolID{protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolAnthropicMessages} {
		out := encode(upstream, ir.ToolSupportFunction)
		var roles []string
		for _, m := range gjson.Get(out, "messages").Array() {
			roles = append(roles, m.Get("role").String())
		}
		if upstream == protocol.ProtocolAnthropicMessages && len(roles) == 5 {
			roles = roles[1:] // the leading placeholder user turn
		}
		require.Equal(t, []string{"assistant", "user", "assistant", "user"}, roles, out)
		require.Contains(t, out, "Task: count files")
	}
	require.Contains(t, encode(protocol.ProtocolOpenAIResponses, ir.ToolSupportAllResponses), `"type":"agent_message"`)
}
