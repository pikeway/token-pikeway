package harness_regression

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/modelinput"
	"github.com/TokenFlux/TokenRouter/internal/modelcatalog"
	catalogtest "github.com/TokenFlux/TokenRouter/internal/modelcatalog/testkit"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/convert"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
	"github.com/TokenFlux/TokenRouter/internal/protocol/testkit"
	"github.com/TokenFlux/TokenRouter/internal/provider/modelrules"
)

// helpers_test.go builds conversion routes from the embedded model catalog, so
// protocol assertions observe the same dialect a production attempt resolves,
// and reads tool history and streams back from any client protocol.

const (
	// Short aliases keep the conversion tables readable.
	messagesProtocol  = protocol.ProtocolAnthropicMessages
	responsesProtocol = protocol.ProtocolOpenAIResponses
	chatProtocol      = protocol.ProtocolOpenAIChatCompletions
	geminiProtocol    = protocol.ProtocolGeminiGenerateContent

	// clientModel is the model name clients ask for; upstreams receive their own.
	clientModel = "client-model"
)

// textProtocols lists the wire protocols that serve both clients and upstreams.
var textProtocols = []protocol.ProtocolID{messagesProtocol, responsesProtocol, chatProtocol, geminiProtocol}

// upstream names one provider endpoint that receives converted requests.
type upstream struct {
	platform     string
	providerType string
	protocol     protocol.ProtocolID
	model        string
}

// toolStep is one element of a tool loop in conversation order. value holds the
// arguments of a call or the text of a result.
type toolStep struct {
	kind, id, name, value string
}

func claude(model string) upstream {
	return upstream{platform: "anthropic", providerType: "apikey", protocol: messagesProtocol, model: model}
}

func gpt(model string) upstream {
	return upstream{platform: "openai", providerType: "apikey", protocol: responsesProtocol, model: model}
}

func gptChat(model string) upstream {
	return upstream{platform: "openai", providerType: "apikey", protocol: chatProtocol, model: model}
}

func gemini(model string) upstream {
	return upstream{platform: "gemini", providerType: "apikey", protocol: geminiProtocol, model: model}
}

// defaultUpstream returns a current catalog model that speaks proto.
func defaultUpstream(proto protocol.ProtocolID) upstream {
	switch proto {
	case messagesProtocol:
		return claude("claude-sonnet-4-5")
	case responsesProtocol:
		return gpt("gpt-5.4")
	case chatProtocol:
		return gptChat("gpt-5.4")
	default:
		return gemini("gemini-2.5-pro")
	}
}

// dialect resolves the conversion dialect of u for body the way a gateway
// attempt does: catalog attributes, conditional request rules, then dialect.
func (u upstream) dialect(t *testing.T, client protocol.ProtocolID, body []byte) ir.Dialect {
	t.Helper()
	resolution := catalogtest.OfflineView().Resolve(modelrules.Target{
		Platform:         u.platform,
		ProviderType:     u.providerType,
		Model:            u.model,
		UpstreamProtocol: string(u.protocol),
		ClientProtocol:   string(client),
	}, modelcatalog.Attributes{}).ForRequest(modelinput.ModelRequestState(body))
	return modelinput.ConversionDialect(t.Context(), nil, resolution, u.protocol)
}

// newExchange converts body for one attempt on u. Deterministic identifiers
// keep failures reproducible.
func newExchange(t *testing.T, client protocol.ProtocolID, u upstream, body []byte) (*convert.Exchange, error) {
	t.Helper()
	return newSessionExchange(t, client, u, body, nil)
}

// newSessionExchange is newExchange with the call memory of a conversation,
// which keeps upstream call IDs and call signatures between turns.
func newSessionExchange(t *testing.T, client protocol.ProtocolID, u upstream, body []byte, calls convert.CallMemory) (*convert.Exchange, error) {
	t.Helper()
	sequence := 0
	// The gateway writes the provider-mapped model before converting; Gemini
	// carries the model in its URL instead.
	if client != geminiProtocol {
		body = withModel(t, body, u.model)
	}
	return convert.NewExchange(body, convert.Options{
		Route:       convert.Route{Client: client, Upstream: u.protocol, Dialect: u.dialect(t, client, body)},
		ClientModel: clientModel,
		Calls:       calls,
		Runtime: ir.Runtime{
			Now: func() time.Time { return time.Unix(1_766_966_400, 0).UTC() },
			NewID: func(prefix string) string {
				sequence++
				return fmt.Sprintf("%s%d", prefix, sequence)
			},
		},
	})
}

func withModel(t *testing.T, body []byte, model string) []byte {
	t.Helper()
	var members map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &members))
	members["model"] = mustJSON(t, model)
	return mustJSON(t, members)
}

// upstreamRequest returns the validated wire body that u receives.
func upstreamRequest(t *testing.T, client protocol.ProtocolID, u upstream, body []byte) []byte {
	t.Helper()
	exchange, err := newExchange(t, client, u, body)
	require.NoError(t, err)
	out, err := exchange.UpstreamRequest()
	require.NoError(t, err)
	requireValidRequest(t, u.protocol, out)
	return out
}

func requireValidRequest(t *testing.T, proto protocol.ProtocolID, body []byte) {
	t.Helper()
	require.Empty(t, testkit.ValidateRequestRules(proto, body, testkit.RequestValidationOptions{
		StrictTopLevel: proto == messagesProtocol,
	}), string(body))
}

// clientResponse converts a buffered upstream reply for a client whose request
// was body.
func clientResponse(t *testing.T, client protocol.ProtocolID, u upstream, body, reply []byte) []byte {
	t.Helper()
	exchange, err := newExchange(t, client, u, body)
	require.NoError(t, err)
	out, err := exchange.Response(reply)
	require.NoError(t, err)
	return out
}

// clientStream converts upstream frames and returns every client frame,
// including those flushed when the upstream ends with cause.
func clientStream(t *testing.T, client protocol.ProtocolID, u upstream, frames []sse.Frame, cause error) ([]sse.Frame, convert.Summary) {
	t.Helper()
	exchange, err := newExchange(t, client, u, minimalRequest(client, true))
	require.NoError(t, err)
	stream := exchange.Stream()
	var out []sse.Frame
	for _, frame := range frames {
		converted, err := stream.Write(frame)
		require.NoError(t, err)
		out = append(out, converted...)
	}
	tail, err := stream.Close(cause)
	require.NoError(t, err)
	return append(out, tail...), stream.Summary()
}

func requireGrammar(t *testing.T, client protocol.ProtocolID, frames []sse.Frame, abnormal bool) {
	t.Helper()
	require.Empty(t, testkit.ValidateStreamGrammar(client, frames, testkit.GrammarOptions{AllowAbnormal: abnormal}), frameText(frames))
}

// minimalRequest returns a one-message request in proto.
func minimalRequest(proto protocol.ProtocolID, stream bool) []byte {
	switch proto {
	case messagesProtocol:
		return fmt.Appendf(nil, `{"model":"m","max_tokens":1024,"stream":%t,"messages":[{"role":"user","content":"hi"}]}`, stream)
	case responsesProtocol:
		return fmt.Appendf(nil, `{"model":"m","stream":%t,"input":"hi"}`, stream)
	case chatProtocol:
		if stream {
			return []byte(`{"model":"m","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`)
		}
		return []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
	default:
		return []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	}
}

// dataFrames wraps JSON payloads as upstream frames. Messages and Responses
// name each frame after its type.
func dataFrames(payloads ...string) []sse.Frame {
	frames := make([]sse.Frame, 0, len(payloads))
	for _, payload := range payloads {
		frames = append(frames, sse.Frame{Event: gjson.Get(payload, "type").String(), Data: []byte(payload)})
	}
	return frames
}

func frameText(frames []sse.Frame) string {
	var out []byte
	for _, frame := range frames {
		out = sse.Append(out, frame)
	}
	return string(out)
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	out, err := json.Marshal(value)
	require.NoError(t, err)
	return out
}

// forEachPair runs check for every ordered pair of different text protocols.
func forEachPair(t *testing.T, check func(t *testing.T, client, target protocol.ProtocolID)) {
	t.Helper()
	for _, client := range textProtocols {
		for _, target := range textProtocols {
			if client != target {
				t.Run(fmt.Sprintf("%s to %s", client, target), func(t *testing.T) { check(t, client, target) })
			}
		}
	}
}

func call(id, name, arguments string) toolStep { return toolStep{"call", id, name, arguments} }

func result(id, text string) toolStep { return toolStep{"result", id, "", text} }

// toolSteps lists the tool calls and results of a request in any protocol.
func toolSteps(t *testing.T, proto protocol.ProtocolID, body []byte) []toolStep {
	t.Helper()
	var steps []toolStep
	switch proto {
	case messagesProtocol:
		for _, message := range gjson.GetBytes(body, "messages").Array() {
			for _, block := range message.Get("content").Array() {
				switch block.Get("type").String() {
				case "tool_use":
					require.Equal(t, "assistant", message.Get("role").String())
					steps = append(steps, call(block.Get("id").String(), block.Get("name").String(), block.Get("input").Raw))
				case "tool_result":
					require.Equal(t, "user", message.Get("role").String())
					steps = append(steps, result(block.Get("tool_use_id").String(), contentText(block.Get("content"))))
				}
			}
		}
	case responsesProtocol:
		for _, item := range gjson.GetBytes(body, "input").Array() {
			switch item.Get("type").String() {
			case "function_call":
				steps = append(steps, call(item.Get("call_id").String(), item.Get("name").String(), item.Get("arguments").String()))
			case "function_call_output":
				steps = append(steps, result(item.Get("call_id").String(), contentText(item.Get("output"))))
			}
		}
	case chatProtocol:
		for _, message := range gjson.GetBytes(body, "messages").Array() {
			for _, tool := range message.Get("tool_calls").Array() {
				steps = append(steps, call(tool.Get("id").String(), tool.Get("function.name").String(), tool.Get("function.arguments").String()))
			}
			if message.Get("role").String() == "tool" {
				steps = append(steps, result(message.Get("tool_call_id").String(), contentText(message.Get("content"))))
			}
		}
	default:
		for _, content := range gjson.GetBytes(body, "contents").Array() {
			for _, part := range content.Get("parts").Array() {
				if function := part.Get("functionCall"); function.Exists() {
					steps = append(steps, call(function.Get("id").String(), function.Get("name").String(), function.Get("args").Raw))
				}
				if response := part.Get("functionResponse"); response.Exists() {
					steps = append(steps, result(response.Get("id").String(), response.Get("response").Raw))
				}
			}
		}
	}
	return steps
}

func requireToolSteps(t *testing.T, want, got []toolStep) {
	t.Helper()
	require.Len(t, got, len(want))
	for i := range want {
		require.Equal(t, [3]string{want[i].kind, want[i].id, want[i].name}, [3]string{got[i].kind, got[i].id, got[i].name}, "step %d", i)
		if want[i].kind == "call" {
			require.JSONEq(t, want[i].value, got[i].value, "step %d", i)
		} else {
			require.Equal(t, want[i].value, got[i].value, "step %d", i)
		}
	}
}

// contentText joins the text of a string or content-part array.
func contentText(content gjson.Result) string {
	if !content.IsArray() {
		return content.String()
	}
	var text strings.Builder
	for _, part := range content.Array() {
		_, _ = text.WriteString(part.Get("text").String())
	}
	return text.String()
}
