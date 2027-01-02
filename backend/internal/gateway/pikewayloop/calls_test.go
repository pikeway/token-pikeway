package pikewayloop

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// exchanges cover the protocols whose requests carry the conversation.
var exchanges = map[protocol.ProtocolID]exchange{
	protocol.ProtocolAnthropicMessages: func(n int, name, arguments, result string) []any {
		id := fmt.Sprint("toolu_", n)
		return []any{
			object{"role": "assistant", "content": []any{object{"type": "text", "text": fmt.Sprint("try ", n)}, object{"type": "tool_use", "id": id, "name": name, "input": json.RawMessage(arguments)}}},
			object{"role": "user", "content": []any{object{"type": "tool_result", "tool_use_id": id, "content": result}}},
		}
	},
	protocol.ProtocolOpenAIChatCompletions: func(n int, name, arguments, result string) []any {
		id := fmt.Sprint("call_", n)
		return []any{
			object{"role": "assistant", "content": nil, "tool_calls": []any{object{"id": id, "type": "function", "function": object{"name": name, "arguments": arguments}}}},
			object{"role": "tool", "tool_call_id": id, "content": result},
		}
	},
	protocol.ProtocolOpenAIResponses: func(n int, name, arguments, result string) []any {
		id := fmt.Sprint("call_", n)
		return []any{
			object{"type": "reasoning", "id": fmt.Sprint("rs_", n), "encrypted_content": "x"},
			object{"type": "function_call", "call_id": id, "name": name, "arguments": arguments},
			object{"type": "function_call_output", "call_id": id, "output": result},
		}
	},
	protocol.ProtocolGeminiGenerateContent: func(_ int, name, arguments, result string) []any {
		return []any{
			object{"role": "model", "parts": []any{object{"functionCall": object{"name": name, "args": json.RawMessage(arguments)}}}},
			object{"role": "user", "parts": []any{object{"functionResponse": object{"name": name, "response": object{"output": result}}}}},
		}
	},
}

type object = map[string]any

// exchange writes one turn of a single call in a protocol.
type exchange func(n int, name, arguments, result string) []any

func conversation(source protocol.ProtocolID, items ...[]any) []byte {
	first := object{"role": "user", "content": "fix the test"}
	if source == protocol.ProtocolGeminiGenerateContent {
		first = object{"role": "user", "parts": []any{object{"text": "fix the test"}}}
	}
	all := []any{first}
	for _, turn := range items {
		all = append(all, turn...)
	}
	body, _ := json.Marshal(object{"model": "m", conversationField[source]: all})
	return body
}

func TestFindLoop_EveryProtocol(t *testing.T) {
	for source, turn := range exchanges {
		t.Run(string(source), func(t *testing.T) {
			var turns [][]any
			turns = append(turns, turn(0, "read", `{"path":"b.go"}`, "other"))
			for n := 1; n <= RemindTurns+1; n++ {
				arguments := `{"path":"a.go","line":1}`
				if n%2 == 0 {
					arguments = `{"line": 1, "path": "a.go"}`
				}
				turns = append(turns, turn(n, "read", arguments, "package a"))
				loop, found := FindLoop(source, conversation(source, turns...))
				require.Equal(t, n >= RemindTurns, found, "%d turns", n)
				if found {
					require.Equal(t, Loop{Turns: n, Tools: []string{"read"}}, loop)
				}
			}
			changed := append(turns, turn(99, "read", `{"path":"a.go","line":1}`, "package b"))
			_, found := FindLoop(source, conversation(source, changed...))
			require.False(t, found, "a changed result is progress")
			_, found = FindLoop(source, conversation(source, append(turns, []any{object{"role": "user", "content": "go on", "parts": []any{object{"text": "go on"}}}})...))
			require.False(t, found, "the user spoke")
		})
	}
}

func TestFindLoop_Waits(t *testing.T) {
	for _, tc := range []struct {
		name, arguments string
		wait            bool
	}{
		{"clock__sleep", `{"for":"CI"}`, true},
		{"waitForCi", `{}`, true},
		{"run", `{"duration_ms":60000}`, true},
		{"Bash", `{"command":"sleep 60 && gh run view 1"}`, true},
		{"wait__read", `{"path":"a"}`, false},
		{"Bash", `{"command":"gh run view 1"}`, false},
		{"awaiter", `{}`, false},
		{"run", `{"timeout":5,"path":"a"}`, false},
	} {
		t.Run(tc.name+tc.arguments, func(t *testing.T) {
			turn := exchanges[protocol.ProtocolAnthropicMessages]
			var turns [][]any
			for n := range RemindTurns {
				turns = append(turns, turn(n, tc.name, tc.arguments, "pending"))
			}
			_, found := FindLoop(protocol.ProtocolAnthropicMessages, conversation(protocol.ProtocolAnthropicMessages, turns...))
			require.Equal(t, !tc.wait, found)
		})
	}
}

func TestFindLoop_DetailsOfATurn(t *testing.T) {
	block := func(n int, result any, extra ...any) []any {
		id := fmt.Sprint("toolu_", n)
		return []any{
			object{"role": "assistant", "content": []any{object{"type": "tool_use", "id": id, "name": "run", "input": object{"c": "go test"}}}},
			object{"role": "user", "content": append([]any{object{"type": "tool_result", "tool_use_id": id, "content": result}}, extra...)},
		}
	}
	for _, tc := range []struct {
		name string
		turn func(n int) []any
		want bool
	}{
		{"run time differs", func(n int) []any { return block(n, fmt.Sprintf("Chunk ID: %d\nWall time: 0.%d seconds\nFAIL", n, n)) }, true},
		{"cache marker moves", func(n int) []any {
			part := object{"type": "text", "text": "FAIL"}
			if n == RemindTurns-1 {
				part["cache_control"] = object{"type": "ephemeral"}
			}
			return block(n, []any{part})
		}, true},
		{"same note after each result", func(n int) []any { return append(block(n, "FAIL"), object{"role": "system", "content": "Be brief."}) }, true},
		{"changed note", func(n int) []any {
			return append(block(n, "FAIL"), object{"role": "system", "content": fmt.Sprint("Step ", n)})
		}, false},
		{"changed reminder in the turn", func(n int) []any {
			return block(n, "FAIL", object{"type": "text", "text": fmt.Sprint(n, " todos left")})
		}, false},
		{"different image", func(n int) []any {
			return block(n, []any{object{"type": "image", "source": object{"data": fmt.Sprint(n)}}})
		}, false},
		{"result of an unknown call differs", func(n int) []any {
			return block(n, "FAIL", object{"type": "tool_result", "tool_use_id": fmt.Sprint("x", n), "content": fmt.Sprint(n)})
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var turns [][]any
			for n := range RemindTurns {
				turns = append(turns, tc.turn(n))
			}
			_, found := FindLoop(protocol.ProtocolAnthropicMessages, conversation(protocol.ProtocolAnthropicMessages, turns...))
			require.Equal(t, tc.want, found)
		})
	}
}

func TestRemind(t *testing.T) {
	note := fmt.Sprintf(reminder, 8)
	for _, tc := range []struct {
		name         string
		source       protocol.ProtocolID
		body         string
		path, want   string
		unchangeable bool
	}{
		{"messages text", protocol.ProtocolAnthropicMessages, `{"messages":[{"role":"user","content":[{"type":"tool_result","content":"a <b>"},{"type":"text","text":"x"}]}]}`, "messages.0.content.0.content", "a <b>\n\n" + note, false},
		{"messages parts", protocol.ProtocolAnthropicMessages, `{"messages":[{"role":"user","content":[{"type":"tool_result","content":[{"type":"text","text":"a"}]}]}]}`, "messages.0.content.0.content.1.text", note, false},
		{"messages without content", protocol.ProtocolAnthropicMessages, `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t"}]},{"role":"system","content":"s"}]}`, "messages.0.content.0.content", note, false},
		{"chat", protocol.ProtocolOpenAIChatCompletions, `{"messages":[{"role":"tool","content":""}]}`, "messages.0.content", note, false},
		{"responses", protocol.ProtocolOpenAIResponses, `{"input":[{"type":"custom_tool_call_output","output":"a"}]}`, "input.0.output", "a\n\n" + note, false},
		{"responses parts", protocol.ProtocolOpenAIResponses, `{"input":[{"type":"function_call_output","output":[{"type":"input_text","text":"a"}]}]}`, "input.0.output.1.type", "input_text", false},
		{"gemini output", protocol.ProtocolGeminiGenerateContent, `{"contents":[{"role":"user","parts":[{"functionResponse":{"response":{"output":"a"}}}]}]}`, "contents.0.parts.0.functionResponse.response.output", "a\n\n" + note, false},
		{"gemini other fields", protocol.ProtocolGeminiGenerateContent, `{"contents":[{"role":"user","parts":[{"functionResponse":{"response":{"ok":true}}}]}]}`, "contents.0.parts.0.functionResponse.response.note", note, false},
		{"no place for text", protocol.ProtocolOpenAIResponses, `{"input":[{"type":"function_call_output","output":{"type":"computer_screenshot"}}]}`, "input.0.output.type", "computer_screenshot", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed, ok := Remind(tc.source, []byte(tc.body), 8)
			require.Equal(t, !tc.unchangeable, ok)
			require.True(t, gjson.ValidBytes(changed))
			require.Equal(t, tc.want, gjson.GetBytes(changed, tc.path).String())
		})
	}
}

func TestLoopNotice_Language(t *testing.T) {
	loop := Loop{Turns: 9, Tools: []string{"read", "read"}}
	english := loop.Notice(protocol.ProtocolAnthropicMessages, []byte(`{"messages":[{"role":"user","content":"请修复"},{"role":"user","content":[{"type":"text","text":"<system-reminder>提醒</system-reminder>"},{"type":"text","text":"fix it"}]}]}`))
	require.Contains(t, english, "(read) ran 9 times")
	chinese := loop.Notice(protocol.ProtocolGeminiGenerateContent, []byte(`{"contents":[{"role":"user","parts":[{"text":"请修复测试"}]},{"role":"user","parts":[{"functionResponse":{}}]}]}`))
	require.True(t, strings.HasPrefix(chinese, "这一轮"))
}

func BenchmarkFindLoop_LongConversation(b *testing.B) {
	turn := exchanges[protocol.ProtocolAnthropicMessages]
	var turns [][]any
	for n := range 200 {
		turns = append(turns, turn(n, "read", fmt.Sprintf(`{"n":%d}`, n), strings.Repeat("line of a file\n", 500)))
	}
	body := conversation(protocol.ProtocolAnthropicMessages, turns...)
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		FindLoop(protocol.ProtocolAnthropicMessages, body)
	}
}
