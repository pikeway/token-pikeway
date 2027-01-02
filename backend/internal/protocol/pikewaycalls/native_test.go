package pikewaycalls

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	offersMessages = `{"tools":[{"name":"read"},{"name":"bash","type":"custom"},{"name":"web_search","type":"web_search_20250305"}]}`
	offersChat     = `{"tools":[{"type":"function","function":{"name":"read"}},{"type":"function","function":{"name":"bash"}}]}`
	readCall       = `<tool_call>{"name":"read","arguments":{"path":"a"}}</tool_call>`
)

func numbered(t *testing.T) func(string) string {
	t.Helper()
	n := 0
	return func(prefix string) string { n++; return fmt.Sprint(prefix, n) }
}

// split cuts text into pieces of a few characters.
func split(text string) (out []string) {
	for runes := []rune(text); len(runes) > 0; {
		n := min(6, len(runes))
		out, runes = append(out, string(runes[:n])), runes[n:]
	}
	return out
}

func deliver(native Native, events []string) (out []string) {
	for _, event := range events {
		for _, body := range native.Event([]byte(event)) {
			out = append(out, string(body))
		}
	}
	for _, body := range native.Flush() {
		out = append(out, string(body))
	}
	return out
}

func messagesEvents(text, stop, realCall string) []string {
	out := []string{`{"type":"message_start","message":{"id":"m"}}`, `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`, `{"type":"content_block_stop","index":0}`, `{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`}
	for _, piece := range split(text) {
		out = append(out, string(set([]byte(`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta"}}`), "delta.text", piece)))
	}
	out = append(out, `{"type":"content_block_stop","index":1}`)
	if realCall != "" {
		out = append(out, `{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"real","name":"`+realCall+`","input":{}}}`, `{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{}"}}`, `{"type":"content_block_stop","index":2}`)
	}
	return append(out, `{"type":"message_delta","delta":{"stop_reason":"`+stop+`"},"usage":{"output_tokens":2}}`, `{"type":"message_stop"}`)
}

// outlineMessages checks the order of blocks and describes them.
func outlineMessages(t *testing.T, events []string) (out []string) {
	t.Helper()
	next, open := int64(0), false
	for _, raw := range events {
		event := gjson.Parse(raw)
		switch event.Get("type").String() {
		case "content_block_start":
			require.False(t, open, raw)
			require.Equal(t, next, event.Get("index").Int(), raw)
			open = true
			if kind := event.Get("content_block.type").String(); kind == "thinking" {
				out = append(out, "thinking")
			} else {
				out = append(out, event.Get("content_block.name").String())
			}
		case "content_block_delta":
			require.True(t, open)
			require.Equal(t, next, event.Get("index").Int(), raw)
			out[len(out)-1] += event.Get("delta.text").String() + event.Get("delta.partial_json").String()
		case "content_block_stop":
			require.True(t, open)
			require.Equal(t, next, event.Get("index").Int(), raw)
			open = false
			next++
		case "message_delta":
			require.False(t, open)
			require.EqualValues(t, 2, event.Get("usage.output_tokens").Int())
			out = append(out, event.Get("delta.stop_reason").String())
		}
	}
	require.Equal(t, "message_stop", gjson.Get(events[len(events)-1], "type").String())
	return out
}

func TestMessages(t *testing.T) {
	for _, tc := range []struct {
		name, text, stop, realCall string
		want                       []string
	}{
		{"call after text", "ok\n" + readCall, "end_turn", "", []string{"thinking", "ok\n", `read{"path":"a"}`, "tool_use"}},
		{"only a call", readCall, "end_turn", "", []string{"thinking", `read{"path":"a"}`, "tool_use"}},
		{"two calls", readCall + `<invoke name="bash"></invoke>`, "end_turn", "", []string{"thinking", `read{"path":"a"}`, `bash{}`, "tool_use"}},
		{"plain text", "a < b", "end_turn", "", []string{"thinking", "a < b", "end_turn"}},
		{"cut by the limit", readCall, "max_tokens", "", []string{"thinking", readCall, "max_tokens"}},
		{"tool of the vendor", `<invoke name="web_search"></invoke>`, "end_turn", "", []string{"thinking", `<invoke name="web_search"></invoke>`, "end_turn"}},
		{"also really called", "ok" + readCall, "tool_use", "read", []string{"thinking", "ok", "read{}", "tool_use"}},
		{"only the real call stays", readCall, "tool_use", "read", []string{"thinking", "read{}", "tool_use"}},
		{"another tool really called", readCall, "tool_use", "bash", []string{"thinking", readCall, "bash{}", "tool_use"}},
		{"empty text", "", "end_turn", "", []string{"thinking", "", "end_turn"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			native := NewMessages([]byte(offersMessages), numbered(t))
			require.Equal(t, tc.want, outlineMessages(t, deliver(native, messagesEvents(tc.text, tc.stop, tc.realCall))))
		})
	}
	t.Run("a stream without calls keeps its bytes", func(t *testing.T) {
		events := messagesEvents("plain words only", "end_turn", "read")
		require.Equal(t, events, deliver(NewMessages([]byte(offersMessages), numbered(t)), events))
	})
	t.Run("broken stream", func(t *testing.T) {
		events := messagesEvents("x"+readCall, "end_turn", "")
		got := strings.Join(deliver(NewMessages([]byte(offersMessages), numbered(t)), events[:len(events)-3]), "\n")
		require.NotContains(t, got, "tool_use")
		require.Contains(t, got, "tool_call")
	})
	t.Run("heartbeat before the block is visible", func(t *testing.T) {
		native := NewMessages([]byte(offersMessages), numbered(t))
		require.Empty(t, native.Event([]byte(`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)))
		require.Equal(t, [][]byte{[]byte(`{"type":"ping"}`)}, native.Event([]byte(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":""}}`)))
	})
	require.Nil(t, NewMessages([]byte(`{"tools":[{"name":"web_search","type":"web_search_20250305"}]}`), nil))
	require.Nil(t, NewMessages([]byte(`{"tools":[{"name":"read"}],"tool_choice":{"type":"none"}}`), nil))
}

func TestMessages_Reply(t *testing.T) {
	reply := func(text, stop, more string) []byte {
		return set([]byte(`{"id":"m","content":[{"type":"thinking","thinking":"t","signature":"s"}`+more+`,{"type":"text","text":""}],"stop_reason":"","usage":{"output_tokens":2}}`), "content."+fmt.Sprint(strings.Count(more, "type")+1)+".text", text, "stop_reason", stop)
	}
	got := NewMessages([]byte(offersMessages), numbered(t)).Reply(reply("ok "+readCall, "end_turn", ""))
	require.JSONEq(t, `{"id":"m","content":[{"type":"thinking","thinking":"t","signature":"s"},{"type":"text","text":"ok "},{"type":"tool_use","id":"toolu_1","name":"read","input":{"path":"a"}}],"stop_reason":"tool_use","usage":{"output_tokens":2}}`, string(got))
	for name, body := range map[string][]byte{
		"plain": reply("ok", "end_turn", ""), "limit": reply(readCall, "max_tokens", ""),
		"real call": reply(readCall, "tool_use", `,{"type":"tool_use","id":"r","name":"read","input":{}}`),
	} {
		require.Equal(t, string(body), string(NewMessages([]byte(offersMessages), numbered(t)).Reply(body)), name)
	}
}

func chatEvents(text, finish, realCall string) []string {
	const chunk = `{"id":"c","object":"chat.completion.chunk","created":7,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":null}]}`
	out := []string{string(set([]byte(chunk), "choices.0.delta", map[string]any{"role": "assistant", "content": ""}))}
	for _, piece := range split(text) {
		out = append(out, string(set([]byte(chunk), "choices.0.delta.content", piece)))
	}
	if realCall != "" {
		out = append(out, string(set([]byte(chunk), "choices.0.delta.tool_calls", []any{map[string]any{"index": 0, "id": "real", "function": map[string]any{"name": realCall, "arguments": "{}"}}})))
	}
	return append(out, string(set([]byte(chunk), "choices.0.finish_reason", finish)), `{"id":"c","choices":[],"usage":{"completion_tokens":2}}`)
}

func outlineChat(t *testing.T, events []string) []string {
	t.Helper()
	text, finish := "", ""
	var calls []string
	for _, raw := range events {
		event := gjson.Parse(raw)
		text += event.Get("choices.0.delta.content").String()
		event.Get("choices.0.delta.tool_calls").ForEach(func(_, call gjson.Result) bool {
			require.EqualValues(t, len(calls), call.Get("index").Int())
			require.NotEmpty(t, call.Get("id").String())
			calls = append(calls, call.Get("function.name").String()+call.Get("function.arguments").String())
			return true
		})
		finish += event.Get("choices.0.finish_reason").String()
	}
	return append(append([]string{text}, calls...), finish)
}

func TestChat(t *testing.T) {
	for _, tc := range []struct {
		name, text, finish, realCall string
		want                         []string
	}{
		{"call after text", "ok\n" + readCall, "stop", "", []string{"ok\n", `read{"path":"a"}`, "tool_calls"}},
		{"two calls", readCall + readCall, "stop", "", []string{"", `read{"path":"a"}`, `read{"path":"a"}`, "tool_calls"}},
		{"plain text", "a < b <", "stop", "", []string{"a < b <", "stop"}},
		{"cut by the limit", readCall, "length", "", []string{readCall, "length"}},
		{"unknown tool", `<invoke name="rm"></invoke>`, "stop", "", []string{`<invoke name="rm"></invoke>`, "stop"}},
		{"also really called", "ok" + readCall, "tool_calls", "read", []string{"ok", "read{}", "tool_calls"}},
		{"another tool really called", readCall, "tool_calls", "bash", []string{readCall, "bash{}", "tool_calls"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := deliver(NewChat([]byte(offersChat), numbered(t)), chatEvents(tc.text, tc.finish, tc.realCall))
			require.Equal(t, tc.want, outlineChat(t, got))
			for _, event := range got {
				require.Equal(t, "c", gjson.Get(event, "id").String())
			}
		})
	}
	t.Run("a stream without calls keeps its bytes", func(t *testing.T) {
		events := chatEvents("plain words only", "stop", "read")
		require.Equal(t, events, deliver(NewChat([]byte(offersChat), numbered(t)), events))
	})
	t.Run("text and finish in one chunk", func(t *testing.T) {
		got := deliver(NewChat([]byte(offersChat), numbered(t)), []string{string(set([]byte(`{"id":"c","choices":[{"index":0,"delta":{"content":""},"finish_reason":"stop"}],"usage":{}}`), "choices.0.delta.content", "ok "+readCall))})
		require.Equal(t, []string{"ok ", `read{"path":"a"}`, "tool_calls"}, outlineChat(t, got))
	})
	t.Run("broken stream", func(t *testing.T) {
		events := chatEvents("x"+readCall, "stop", "")
		require.Equal(t, []string{"x" + readCall, ""}, outlineChat(t, deliver(NewChat([]byte(offersChat), numbered(t)), events[:len(events)-2])))
	})
	require.Nil(t, NewChat([]byte(`{"tools":[]}`), nil))
	require.Nil(t, NewChat([]byte(`{"tools":[{"function":{"name":"read"}}],"tool_choice":"none"}`), nil))
}

func TestChat_Reply(t *testing.T) {
	body := set([]byte(`{"id":"c","choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"stop"}],"usage":{"completion_tokens":2}}`), "choices.0.message.content", readCall)
	require.JSONEq(t, `{"id":"c","choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"read","arguments":"{\"path\":\"a\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"completion_tokens":2}}`, string(NewChat([]byte(offersChat), numbered(t)).Reply(body)))
	cut := set(body, "choices.0.finish_reason", "length")
	require.Equal(t, string(cut), string(NewChat([]byte(offersChat), numbered(t)).Reply(cut)))
}
