package convert

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
)

const summaryOutput = `[{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"**One**"},{"type":"summary_text","text":"**Two**"},{"type":"summary_text","text":"\\nThree"}]},
	{"type":"reasoning","id":"rs_2","summary":[{"type":"summary_text","text":"Four"}]},
	{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"done"}]}]`

const (
	chatReasoning     = "**One**\n\n**Two**\nThree\n\nFour"
	messagesReasoning = "**One**\n\n**Two**\nThree|Four"
)

// summaryReply converts a Responses answer for client, buffered from JSON,
// buffered from the stream and streamed, and returns the reasoning of each.
// Messages blocks are separated by a bar.
func summaryReply(t *testing.T, client protocol.ProtocolID, deltas bool) []string {
	t.Helper()
	output := strings.ReplaceAll(summaryOutput, `\\n`, `\n`)
	completed := `{"id":"r","object":"response","status":"completed","model":"m","output":` + output + `}`
	newExchange := func() *Exchange {
		x, err := NewExchange([]byte(`{"model":"m","max_tokens":9,"messages":[{"role":"user","content":"hi"}]}`), Options{
			Route: Route{Client: client, Upstream: protocol.ProtocolOpenAIResponses}, Runtime: newDeterministicRuntime(),
		})
		require.NoError(t, err)
		return x
	}
	frames := []string{`{"type":"response.created","response":{"id":"r","model":"m"}}`}
	if deltas {
		frames = append(frames, `{"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[]}}`,
			`{"type":"response.reasoning_summary_text.delta","output_index":0,"summary_index":0,"delta":"**On"}`,
			`{"type":"response.reasoning_summary_text.delta","output_index":0,"summary_index":0,"delta":"e**"}`,
			`{"type":"response.reasoning_summary_text.delta","output_index":0,"summary_index":1,"delta":"**Two**"}`)
	}
	for i, item := range gjson.Parse(output).Array() {
		index := string(rune('0' + i))
		frames = append(frames, `{"type":"response.output_item.done","output_index":`+index+`,"item":`+item.Raw+`}`)
	}
	frames = append(frames, `{"type":"response.completed","response":`+completed+`}`)

	readBody := func(body []byte) string {
		if client == protocol.ProtocolOpenAIChatCompletions {
			return gjson.GetBytes(body, "choices.0.message.reasoning_content").String()
		}
		var blocks []string
		for _, block := range gjson.GetBytes(body, `content.#(type=="thinking")#.thinking`).Array() {
			blocks = append(blocks, block.String())
		}
		return strings.Join(blocks, "|")
	}
	body, err := newExchange().Response([]byte(completed))
	require.NoError(t, err)
	got := []string{readBody(body)}

	buffer, stream := newExchange().Buffer(), newExchange().Stream()
	var streamed strings.Builder
	block := int64(-1)
	for _, data := range frames {
		frame := sse.Frame{Event: gjson.Get(data, "type").String(), Data: []byte(data)}
		require.NoError(t, buffer.Write(frame))
		out, err := stream.Write(frame)
		require.NoError(t, err)
		for _, f := range out {
			text := gjson.GetBytes(f.Data, "choices.0.delta.reasoning_content").String() + gjson.GetBytes(f.Data, "delta.thinking").String()
			if index := gjson.GetBytes(f.Data, "index").Int(); text != "" && client == protocol.ProtocolAnthropicMessages {
				if block >= 0 && block != index {
					_, _ = streamed.WriteString("|")
				}
				block = index
			}
			_, _ = streamed.WriteString(text)
		}
	}
	body, err = buffer.Close(nil)
	require.NoError(t, err)
	return append(got, readBody(body), streamed.String())
}

// TestReasoningSummaryPartsAreSeparated covers every way an answer with several
// summary parts reaches clients that know only one reasoning text.
func TestReasoningSummaryPartsAreSeparated(t *testing.T) {
	for client, want := range map[protocol.ProtocolID]string{
		protocol.ProtocolOpenAIChatCompletions: chatReasoning,
		protocol.ProtocolAnthropicMessages:     messagesReasoning,
	} {
		for _, deltas := range []bool{true, false} {
			require.Equal(t, []string{want, want, want}, summaryReply(t, client, deltas), "%s deltas=%t", client, deltas)
		}
	}
}

// TestRefusalPartEndsMessagesWithRefusal checks the stop reason of an answer
// that the upstream completed with a refusal.
func TestRefusalPartEndsMessagesWithRefusal(t *testing.T) {
	x, err := NewExchange([]byte(`{"model":"m","max_tokens":9,"messages":[{"role":"user","content":"hi"}]}`), Options{
		Route: Route{Client: protocol.ProtocolAnthropicMessages, Upstream: protocol.ProtocolOpenAIResponses}, Runtime: newDeterministicRuntime(),
	})
	require.NoError(t, err)
	const reply = `{"id":"r","object":"response","status":"completed","model":"m","output":[{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"refusal","refusal":"I cannot help."}]}]}`
	body, err := x.Response([]byte(reply))
	require.NoError(t, err)
	require.Equal(t, "refusal", gjson.GetBytes(body, "stop_reason").String())
	require.Equal(t, "I cannot help.", gjson.GetBytes(body, "content.0.text").String())

	stream := x.Stream()
	var out []byte
	for _, data := range []string{`{"type":"response.created","response":{"id":"r","model":"m"}}`, `{"type":"response.completed","response":` + reply + `}`} {
		frames, err := stream.Write(sse.Frame{Event: gjson.Get(data, "type").String(), Data: []byte(data)})
		require.NoError(t, err)
		out = append(out, formatSSEFrames(frames)...)
	}
	require.Contains(t, string(out), `"stop_reason":"refusal"`)
}

// TestRefusalExplanationReachesClient checks that the category and explanation
// of a declined Claude request survive conversion.
func TestRefusalExplanationReachesClient(t *testing.T) {
	const details = `{"type":"refusal","category":"cyber","explanation":"Blocked by policy."}`
	reply := func(content, details string) []byte {
		return []byte(`{"id":"r","type":"message","role":"assistant","model":"m","content":[` + content + `],"stop_reason":"refusal","stop_sequence":null,"stop_details":` + details + `,"usage":{"input_tokens":1,"output_tokens":1}}`)
	}
	requests := map[protocol.ProtocolID]string{
		protocol.ProtocolOpenAIResponses:       `{"model":"m","input":"hi"}`,
		protocol.ProtocolOpenAIChatCompletions: `{"model":"m","messages":[{"role":"user","content":"hi"}]}`,
		protocol.ProtocolAnthropicMessages:     `{"model":"m","max_tokens":9,"messages":[{"role":"user","content":"hi"}]}`,
	}
	convert := func(client protocol.ProtocolID, content, details string) (string, string) {
		x, err := NewExchange([]byte(requests[client]), Options{
			Route: Route{Client: client, Upstream: protocol.ProtocolAnthropicMessages}, Runtime: newDeterministicRuntime(),
		})
		require.NoError(t, err)
		body, err := x.Response(reply(content, details))
		require.NoError(t, err)

		stream := x.Stream()
		var out []byte
		for _, data := range []string{
			`{"type":"message_start","message":{"id":"r","type":"message","role":"assistant","model":"m","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}`,
			`{"type":"message_delta","delta":{"stop_reason":"refusal","stop_sequence":null,"stop_details":` + details + `},"usage":{"output_tokens":1}}`,
			`{"type":"message_stop"}`,
		} {
			frames, err := stream.Write(sse.Frame{Event: gjson.Get(data, "type").String(), Data: []byte(data)})
			require.NoError(t, err)
			out = append(out, formatSSEFrames(frames)...)
		}
		return string(body), string(out)
	}

	body, events := convert(protocol.ProtocolOpenAIResponses, "", details)
	require.JSONEq(t, `{"code":"cyber","message":"Blocked by policy."}`, gjson.Get(body, "error").Raw)
	require.Equal(t, "content_filter", gjson.Get(body, "incomplete_details.reason").String())
	require.Contains(t, events, `"message":"Blocked by policy."`)
	require.Contains(t, events, `"code":"cyber"`)

	body, events = convert(protocol.ProtocolOpenAIChatCompletions, "", details)
	require.Equal(t, "Blocked by policy.", gjson.Get(body, "choices.0.message.refusal").String())
	require.Contains(t, events, `"refusal":"Blocked by policy."`)

	body, events = convert(protocol.ProtocolAnthropicMessages, "", details)
	require.JSONEq(t, details, gjson.Get(body, "stop_details").Raw)
	require.Contains(t, events, `"explanation":"Blocked by policy."`)

	body, _ = convert(protocol.ProtocolOpenAIResponses, "", `{"type":"refusal","category":null,"explanation":null}`)
	require.False(t, gjson.Get(body, "error").IsObject())
}
