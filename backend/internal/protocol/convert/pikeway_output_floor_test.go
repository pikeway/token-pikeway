package convert

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// pikeway_output_floor_test.go verifies optional floors on encoded cross-protocol Responses requests.

func TestPikewayResponsesOutputFloor(t *testing.T) {
	for _, source := range []struct {
		protocol protocol.ProtocolID
		body     string
	}{
		{protocol.ProtocolOpenAIChatCompletions, `{"model":"gpt-test","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`},
		{protocol.ProtocolAnthropicMessages, `{"model":"gpt-test","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`},
		{protocol.ProtocolGeminiGenerateContent, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":8}}`},
	} {
		for _, floor := range []int64{-1, 0, 64, 256} {
			t.Run(string(source.protocol)+"/"+strconv.FormatInt(floor, 10), func(t *testing.T) {
				dialect := ir.Dialect{}
				want := int64(128)
				if floor >= 0 {
					dialect.Pikeway.MinResponsesOutputTokens = &floor
					want = max(8, floor)
				}
				exchange, err := NewExchange([]byte(source.body), Options{Route: Route{Client: source.protocol, Upstream: protocol.ProtocolOpenAIResponses, Dialect: dialect}})
				require.NoError(t, err)
				body, err := exchange.UpstreamRequest()
				require.NoError(t, err)
				require.Equal(t, want, gjson.GetBytes(body, "max_output_tokens").Int())
			})
		}
	}
	exchange, err := NewExchange([]byte(`{"model":"gpt-test","max_output_tokens":8,"input":"hi"}`), Options{Route: Route{Client: protocol.ProtocolOpenAIResponses, Upstream: protocol.ProtocolOpenAIResponses}})
	require.NoError(t, err)
	body, err := exchange.UpstreamRequest()
	require.NoError(t, err)
	require.Equal(t, int64(8), gjson.GetBytes(body, "max_output_tokens").Int())
}
