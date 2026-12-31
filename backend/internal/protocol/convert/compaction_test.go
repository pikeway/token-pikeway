package convert

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

// compactionBody is a Codex compaction request with tool history, a hosted tool
// and settings that would shape an ordinary answer.
const compactionBody = `{"model":"m","stream":true,"parallel_tool_calls":true,"tool_choice":"auto",
	"text":{"format":{"type":"json_schema","name":"x","schema":{"type":"object"}}},
	"tools":[{"type":"function","name":"read","parameters":{"type":"object","properties":{}}},{"type":"web_search"}],
	"input":[
		{"type":"message","role":"user","content":[{"type":"input_text","text":"fix the bug"}]},
		{"type":"function_call","call_id":"call_1","name":"read","arguments":"{}"},
		{"type":"function_call_output","call_id":"call_1","output":"file text"},
		{"type":"compaction_trigger"}]}`

func newCompactionExchange(t *testing.T, upstream protocol.ProtocolID, body string) *Exchange {
	t.Helper()
	x, err := NewExchange([]byte(body), Options{
		Route:       Route{Client: protocol.ProtocolOpenAIResponses, Upstream: upstream, Dialect: ir.Dialect{Tools: ir.ToolSupportFunction}},
		ClientModel: "m",
		Runtime:     newDeterministicRuntime(),
	})
	require.NoError(t, err)
	return x
}

// readCompactionItem returns the summary of the only item in output.
func readCompactionItem(t *testing.T, output gjson.Result) string {
	t.Helper()
	require.Len(t, output.Array(), 1, output.Raw)
	item := output.Get("0")
	require.Equal(t, "compaction", item.Get("type").String())
	require.True(t, strings.HasPrefix(item.Get("id").String(), "cmp_"), item.Raw)
	carrier, ok := ir.ParseCarrier(item.Get("encrypted_content").String())
	require.True(t, ok, item.Raw)
	require.Equal(t, ir.SchemePlain, carrier.Scheme)
	return carrier.Text
}

// TestCompactionTriggerBecomesSummaryTurn expects every converted upstream to
// receive the history and one summary prompt, with tools declared but disabled.
func TestCompactionTriggerBecomesSummaryTurn(t *testing.T) {
	for _, tc := range []struct {
		upstream   protocol.ProtocolID
		toolChoice string // path of the disabled tool choice
		none       string
	}{
		{protocol.ProtocolGeminiGenerateContent, "toolConfig.functionCallingConfig.mode", "NONE"},
		{protocol.ProtocolAnthropicMessages, "tool_choice.type", "none"},
		{protocol.ProtocolOpenAIChatCompletions, "tool_choice", "none"},
	} {
		t.Run(string(tc.upstream), func(t *testing.T) {
			out, err := newCompactionExchange(t, tc.upstream, compactionBody).UpstreamRequest()
			require.NoError(t, err)
			body := string(out)
			require.Equal(t, tc.none, gjson.Get(body, tc.toolChoice).String(), body)
			require.Equal(t, 1, strings.Count(body, "Your task is to produce a faithful"), body)
			require.Less(t, strings.Index(body, "file text"), strings.Index(body, "Your task is to produce a faithful"))
			require.Contains(t, body, "fix the bug")
			require.Contains(t, body, `"read"`)
			for _, absent := range []string{"compaction_trigger", "web_search", "googleSearch", "google_search", "json_schema", "responseSchema", "responseMimeType"} {
				require.NotContains(t, body, absent)
			}
		})
	}
}

// TestCompactionRequiresConversation rejects a trigger without any history.
func TestCompactionRequiresConversation(t *testing.T) {
	_, err := NewExchange([]byte(`{"model":"m","input":[{"type":"compaction_trigger"}]}`), Options{
		Route: Route{Client: protocol.ProtocolOpenAIResponses, Upstream: protocol.ProtocolGeminiGenerateContent},
	})
	require.ErrorIs(t, err, errCompactionInput)
}

// geminiCompactionFrame returns one Gemini stream frame.
func geminiCompactionFrame(parts, finish string) sse.Frame {
	body := `{"candidates":[{"index":0,"content":{"role":"model","parts":[` + parts + `]}`
	if finish != "" {
		body += `,"finishReason":"` + finish + `"`
	}
	return sse.Frame{Data: []byte(body + `}],"usageMetadata":{"promptTokenCount":9,"candidatesTokenCount":4,"totalTokenCount":13}}`)}
}

// TestCompactionStreamReturnsOneItem expects one compaction item in place of the
// streamed summary and thoughts, with the usage of the summary turn.
func TestCompactionStreamReturnsOneItem(t *testing.T) {
	x := newCompactionExchange(t, protocol.ProtocolGeminiGenerateContent, compactionBody)
	stream := x.Stream()
	var frames []sse.Frame
	for _, in := range []sse.Frame{
		geminiCompactionFrame(`{"text":"thinking","thought":true}`, ""),
		geminiCompactionFrame(`{"text":"first "}`, ""),
		geminiCompactionFrame(`{"text":"second"}`, "STOP"),
	} {
		out, err := stream.Write(in)
		require.NoError(t, err)
		frames = append(frames, out...)
	}
	for _, frame := range frames {
		require.False(t, frame.Semantic, string(frame.Data))
	}
	tail, err := stream.Close(nil)
	require.NoError(t, err)
	frames = append(frames, tail...)

	var done, completed gjson.Result
	added := 0
	for _, frame := range frames {
		event := gjson.ParseBytes(frame.Data)
		switch event.Get("type").String() {
		case "response.output_item.added":
			added++
		case "response.output_item.done":
			done = event.Get("item")
		case "response.completed":
			completed = event.Get("response")
		case "response.output_text.delta", "response.reasoning_summary_text.delta":
			t.Fatalf("summary leaked: %s", frame.Data)
		}
	}
	require.Equal(t, 1, added)
	require.Equal(t, "first second", readCompactionItem(t, completed.Get("output")))
	require.Equal(t, completed.Get("output.0.encrypted_content").String(), done.Get("encrypted_content").String())
	require.EqualValues(t, 9, completed.Get("usage.input_tokens").Int())
	require.True(t, stream.Summary().HasContent)
	require.Nil(t, stream.Summary().Err)
}

// TestCompactionBufferedAndUnary expects the same item from a folded stream and
// from a complete upstream response.
func TestCompactionBufferedAndUnary(t *testing.T) {
	x := newCompactionExchange(t, protocol.ProtocolGeminiGenerateContent, compactionBody)
	buffer := x.Buffer()
	frame := geminiCompactionFrame(`{"text":"summary"}`, "STOP")
	require.NoError(t, buffer.Write(frame))
	folded, err := buffer.Close(nil)
	require.NoError(t, err)
	unary, err := x.Response(frame.Data)
	require.NoError(t, err)
	for _, out := range [][]byte{folded, unary} {
		require.Equal(t, "completed", gjson.GetBytes(out, "status").String())
		require.Equal(t, "summary", readCompactionItem(t, gjson.GetBytes(out, "output")))
	}
}

// TestCompactionRejectsUnusableSummary expects an error, never an item, when the
// output cannot replace the conversation.
func TestCompactionRejectsUnusableSummary(t *testing.T) {
	for name, frame := range map[string]sse.Frame{
		"cut off":   geminiCompactionFrame(`{"text":"half a"}`, "MAX_TOKENS"),
		"filtered":  geminiCompactionFrame(`{"text":"half a"}`, "SAFETY"),
		"empty":     geminiCompactionFrame(`{"text":" "}`, "STOP"),
		"thoughts":  geminiCompactionFrame(`{"text":"hm","thought":true}`, "STOP"),
		"tool call": geminiCompactionFrame(`{"text":"a"},{"functionCall":{"name":"read","args":{}}}`, "STOP"),
	} {
		t.Run(name, func(t *testing.T) {
			x := newCompactionExchange(t, protocol.ProtocolGeminiGenerateContent, compactionBody)
			stream := x.Stream()
			frames, err := stream.Write(frame)
			require.NoError(t, err)
			tail, err := stream.Close(nil)
			require.NoError(t, err)
			frames = append(frames, tail...)
			require.NotNil(t, stream.Summary().Err)
			require.Equal(t, "compaction_failed", stream.Summary().Err.Code)
			require.Equal(t, "response.failed", gjson.GetBytes(frames[len(frames)-1].Data, "type").String())
			require.NotContains(t, string(formatSSEFrames(frames)), `"compaction"`)

			buffer := x.Buffer()
			require.NoError(t, buffer.Write(frame))
			_, err = buffer.Close(nil)
			require.True(t, IsCompactionFailure(err), err)
			_, err = x.Response(frame.Data)
			require.True(t, IsCompactionFailure(err), err)
		})
	}
}

// TestCompactionItemContinuesConversation replays a returned item on converted
// and native upstreams, which must both receive the summary as a user message.
func TestCompactionItemContinuesConversation(t *testing.T) {
	envelope, err := ir.FormatCarrier(ir.Carrier{Scheme: ir.SchemePlain, Text: "we fixed the bug"})
	require.NoError(t, err)
	const want = "<conversation_summary>\nwe fixed the bug\n</conversation_summary>"
	body := `{"model":"m","input":[{"type":"message","role":"user","content":"old"},{"type":"compaction","id":"cmp_1","encrypted_content":"` + envelope + `"},{"type":"message","role":"user","content":"go on"}]}`

	out, err := newCompactionExchange(t, protocol.ProtocolOpenAIChatCompletions, body).UpstreamRequest()
	require.NoError(t, err)
	require.Equal(t, want, gjson.GetBytes(out, "messages.1.content").String(), string(out))
	require.Equal(t, "user", gjson.GetBytes(out, "messages.1.role").String())
	require.NotContains(t, string(out), "Your task is to produce")

	native, _, applied, err := PrepareNativeReplayWithStatus(Route{Client: protocol.ProtocolOpenAIResponses, Upstream: protocol.ProtocolOpenAIResponses}, []byte(body))
	require.NoError(t, err)
	require.True(t, applied)
	require.Equal(t, want, gjson.GetBytes(native, "input.1.content.0.text").String(), string(native))
	require.Equal(t, "user", gjson.GetBytes(native, "input.1.role").String())
	require.NotContains(t, string(native), "trc1:")

	// Another producer's ciphertext stays for upstreams that can read it.
	foreign := `{"model":"m","input":[{"type":"compaction","encrypted_content":"gAAAAopaque"},{"type":"message","role":"user","content":"trc1:"}]}`
	native, _, applied, err = PrepareNativeReplayWithStatus(Route{Client: protocol.ProtocolOpenAIResponses, Upstream: protocol.ProtocolOpenAIResponses}, []byte(foreign))
	require.NoError(t, err)
	require.False(t, applied)
	require.Equal(t, foreign, string(native))
}
