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

const (
	commentaryItem = `{"type":"message","id":"msg_1","role":"assistant","status":"completed","phase":"commentary","content":[{"type":"output_text","text":"Checking.","annotations":[]}]}`
	answerItem     = `{"type":"message","id":"msg_2","role":"assistant","status":"completed","phase":"final_answer","content":[{"type":"output_text","text":"{\"ok\":true}","annotations":[{"type":"url_citation","url":"https://example.com","title":"t","start_index":1,"end_index":5}]}]}`
)

// phasedFrames streams the commentary and the answer as Codex does.
func phasedFrames() []sse.Frame {
	event := func(data string) sse.Frame {
		return sse.Frame{Event: gjson.Get(data, "type").String(), Data: []byte(data)}
	}
	frames := []sse.Frame{event(`{"type":"response.created","response":{"id":"resp_1","object":"response","model":"m","status":"in_progress","output":[]}}`)}
	for index, item := range []string{commentaryItem, answerItem} {
		n := string(rune('0' + index))
		id, phase := gjson.Get(item, "id").String(), gjson.Get(item, "phase").String()
		target := `"output_index":` + n + `,"item_id":"` + id + `","content_index":0`
		frames = append(frames,
			event(`{"type":"response.output_item.added","output_index":`+n+`,"item":{"type":"message","id":"`+id+`","role":"assistant","status":"in_progress","phase":"`+phase+`","content":[]}}`),
			event(`{"type":"response.content_part.added",`+target+`,"part":{"type":"output_text","text":"","annotations":[]}}`))
		for _, piece := range strings.SplitAfter(gjson.Get(item, "content.0.text").String(), "ing") {
			if piece != "" {
				frames = append(frames, event(`{"type":"response.output_text.delta",`+target+`,"delta":`+gjson.Parse(quote(piece)).Raw+`}`))
			}
		}
		frames = append(frames,
			event(`{"type":"response.content_part.done",`+target+`,"part":`+gjson.Get(item, "content.0").Raw+`}`),
			event(`{"type":"response.output_item.done","output_index":`+n+`,"item":`+item+`}`))
	}
	return append(frames, event(`{"type":"response.completed","response":{"id":"resp_1","object":"response","model":"m","status":"completed","output":[`+
		commentaryItem+`,`+answerItem+`],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`))
}

func quote(text string) string { return string(rawJSON(text)) }

// answers returns the client's answer from a streamed, a folded and a buffered
// upstream response. The streamed one is decoded and encoded again.
func answers(t *testing.T, client protocol.ProtocolID, request string) map[string]string {
	t.Helper()
	open := func() *Exchange {
		x, err := NewExchange([]byte(request), Options{
			Route:       Route{Client: client, Upstream: protocol.ProtocolOpenAIResponses},
			ClientModel: "m",
			Runtime:     newDeterministicRuntime(),
		})
		require.NoError(t, err)
		return x
	}

	stream, buffer := open().Stream(), open().Buffer()
	var frames []sse.Frame
	for _, frame := range phasedFrames() {
		out, err := stream.Write(frame)
		require.NoError(t, err)
		frames = append(frames, out...)
		require.NoError(t, buffer.Write(frame))
	}
	tail, err := stream.Close(nil)
	require.NoError(t, err)
	_, streamed := decodeRawStreamToResponse(t, client, formatSSEFrames(append(frames, tail...)))
	codec, err := lookupClientCodec(client)
	require.NoError(t, err)
	restored, _, err := codec.EncodeResponse(streamed, open().clientView())
	require.NoError(t, err)
	folded, err := buffer.Close(nil)
	require.NoError(t, err)

	complete := phasedFrames()
	whole, err := open().Response([]byte(gjson.GetBytes(complete[len(complete)-1].Data, "response").Raw))
	require.NoError(t, err)
	return map[string]string{"streamed": string(restored), "folded": string(folded), "buffered": string(whole)}
}

// TestPhasedAnswer delivers an answer made of a comment and a final message to
// every client protocol.
func TestPhasedAnswer(t *testing.T) {
	const text = "Checking.\n\n" + `{"ok":true}`
	for name, tc := range map[string]struct {
		client  protocol.ProtocolID
		request string
		check   func(t *testing.T, out gjson.Result)
	}{
		"Chat": {protocol.ProtocolOpenAIChatCompletions, `{"model":"m","messages":[{"role":"user","content":"go"}]}`, func(t *testing.T, out gjson.Result) {
			require.Equal(t, text, out.Get("choices.0.message.content").String())
		}},
		"Chat with JSON output": {protocol.ProtocolOpenAIChatCompletions, `{"model":"m","messages":[{"role":"user","content":"go"}],"response_format":{"type":"json_object"}}`, func(t *testing.T, out gjson.Result) {
			require.Equal(t, `{"ok":true}`, out.Get("choices.0.message.content").String())
			require.Equal(t, "Checking.", out.Get("choices.0.message.reasoning_content").String())
		}},
		"GenerateContent": {protocol.ProtocolGeminiGenerateContent, `{"contents":[{"role":"user","parts":[{"text":"go"}]}]}`, func(t *testing.T, out gjson.Result) {
			var joined strings.Builder
			for _, part := range out.Get("candidates.0.content.parts.#.text").Array() {
				_, _ = joined.WriteString(part.String())
			}
			require.Equal(t, text, joined.String())
		}},
		"Messages": {protocol.ProtocolAnthropicMessages, `{"model":"m","max_tokens":9,"messages":[{"role":"user","content":"go"}]}`, func(t *testing.T, out gjson.Result) {
			require.Equal(t, "Checking.", out.Get("content.0.text").String())
			require.Equal(t, `{"ok":true}`, out.Get("content.1.text").String())
		}},
		"Responses": {protocol.ProtocolOpenAIResponses, `{"model":"m","input":"go"}`, func(t *testing.T, out gjson.Result) {
			require.Equal(t, "commentary", out.Get("output.0.phase").String())
			require.Equal(t, "final_answer", out.Get("output.1.phase").String())
			require.False(t, out.Get("output.0.content.0.phase").Exists())
		}},
	} {
		t.Run(name, func(t *testing.T) {
			for mode, out := range answers(t, tc.client, tc.request) {
				t.Run(mode, func(t *testing.T) {
					defer func() {
						if t.Failed() {
							t.Log(out)
						}
					}()
					tc.check(t, gjson.Parse(out))
				})
			}
		})
	}
}

// TestPhaseHistory replays assistant text with its phase where the upstream
// knows phases and without it elsewhere.
func TestPhaseHistory(t *testing.T) {
	const call = `{"type":"function_call","call_id":"c1","name":"run","arguments":"{}"},{"type":"function_call_output","call_id":"c1","output":"ok"}`
	codexHistory := `{"model":"m","tools":[{"type":"function","name":"run","parameters":{"type":"object"},"strict":false}],"input":[{"type":"message","role":"user","content":"go"},` +
		commentaryItem + `,` + call + `,` + answerItem + `,{"type":"message","role":"user","content":"more"}]}`

	t.Run("Codex to Responses", func(t *testing.T) {
		out, _ := convertWithLimits(t, protocol.ProtocolOpenAIResponses, protocol.ProtocolOpenAIResponses, ir.Dialect{}, codexHistory, true)
		require.Equal(t, `["commentary","final_answer"]`, gjson.Get(out, "input.#.phase").Raw, out)
	})
	t.Run("Codex to Chat", func(t *testing.T) {
		out, losses := convertWithLimits(t, protocol.ProtocolOpenAIResponses, protocol.ProtocolOpenAIChatCompletions, ir.Dialect{}, codexHistory, false)
		require.NotContains(t, out, "commentary")
		require.Contains(t, losses, ir.Loss{Kind: ir.LossExtraDropped, Path: "messages[1].parts[0]", Detail: "phase"})
	})

	claudeHistory := `{"model":"m","max_tokens":9,"tools":[{"name":"run","input_schema":{"type":"object"}}],"messages":[
		{"role":"user","content":"go"},
		{"role":"assistant","content":[{"type":"text","text":"Checking."},{"type":"tool_use","id":"c1","name":"run","input":{}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"c1","content":"ok"}]},
		{"role":"assistant","content":"Done."},
		{"role":"user","content":"more"}]}`
	t.Run("Claude to GPT with phases", func(t *testing.T) {
		out, _ := convertWithLimits(t, protocol.ProtocolAnthropicMessages, protocol.ProtocolOpenAIResponses, ir.Dialect{MessagePhases: true}, claudeHistory, false)
		require.Equal(t, `["commentary","final_answer"]`, gjson.Get(out, "input.#.phase").Raw, out)
	})
	t.Run("Claude to other Responses models", func(t *testing.T) {
		out, _ := convertWithLimits(t, protocol.ProtocolAnthropicMessages, protocol.ProtocolOpenAIResponses, ir.Dialect{}, claudeHistory, false)
		require.NotContains(t, out, `"phase"`)
	})
}
