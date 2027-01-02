package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_text_calls_scenario_test.go sends a reply with a written tool call
// through the assembled gateway, on native and converted routes.

// writtenCallUpstream answers Messages and Chat requests with text that holds a call.
func writtenCallUpstream(t *testing.T) *historyUpstream {
	t.Helper()
	const text = "I will read it.\n<tool_call>{\"name\":\"read\",\"arguments\":{\"path\":\"a.go\"}}</tool_call>"
	up := &historyUpstream{}
	up.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		up.record(body)
		messages := strings.HasSuffix(r.URL.Path, "/messages")
		if !strings.Contains(string(body), `"stream":true`) {
			w.Header().Set("Content-Type", "application/json")
			quoted, _ := json.Marshal(text)
			reply := `{"id":"c","object":"chat.completion","created":1,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":` + string(quoted) + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`
			if messages {
				reply = `{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-4-5-20250929","content":[{"type":"text","text":` + string(quoted) + `}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`
			}
			w.Header().Set("Content-Length", fmt.Sprint(len(reply)))
			_, _ = io.WriteString(w, reply)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(event string) {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
			_ = http.NewResponseController(w).Flush()
		}
		if messages {
			send(`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-4-5-20250929","content":[],"usage":{"input_tokens":3,"output_tokens":1}}}`)
			send(`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
		}
		for piece := range strings.SplitAfterSeq(text, " ") {
			for piece != "" {
				n := min(7, len(piece))
				quoted, _ := json.Marshal(piece[:n])
				piece = piece[n:]
				if messages {
					send(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":` + string(quoted) + `}}`)
				} else {
					send(`{"id":"c","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"content":` + string(quoted) + `},"finish_reason":null}]}`)
				}
			}
		}
		if messages {
			send(`{"type":"content_block_stop","index":0}`)
			send(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`)
			send(`{"type":"message_stop"}`)
			return
		}
		send(`{"id":"c","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`)
		send(`{"id":"c","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
		send(`[DONE]`)
	}))
	t.Cleanup(up.Close)
	return up
}

func TestPikewayTextCallsReachTheClient(t *testing.T) {
	requests := map[string][2]string{
		"/v1/messages":         {`{"model":"claude-sonnet-4-5","max_tokens":100,"stream":%t,"tools":[{"name":"read","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"hi"}]}`, `"type":"tool_use"`},
		"/v1/chat/completions": {`{"model":"gpt-4o","stream":%t,"tools":[{"type":"function","function":{"name":"read","parameters":{"type":"object"}}}],"messages":[{"role":"user","content":"hi"}]}`, `"finish_reason":"tool_calls"`},
		"/v1/responses":        {`{"model":"gpt-5","stream":%t,"tools":[{"type":"function","name":"read","parameters":{"type":"object"}}],"input":"hi"}`, `"type":"function_call"`},
	}
	for _, target := range historyTargets() {
		if target.name != "openai_chat" && target.name != "anthropic_apikey" && target.name != "anthropic_passthrough" {
			continue
		}
		for path, request := range requests {
			for _, stream := range []bool{false, true} {
				t.Run(fmt.Sprint(target.name, path, " ", stream), func(t *testing.T) {
					up := writtenCallUpstream(t)
					lab, gw := newHistoryLab(t, up, target, stopLoops)
					status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, path, fmt.Sprintf(request[0], stream))
					require.Equal(t, http.StatusOK, status, reply)
					require.Contains(t, strings.ReplaceAll(reply, `": "`, `":"`), request[1], reply)
					require.NotContains(t, reply, "tool_call>", "the markup is gone")
					require.Contains(t, reply, "a.go")
					if !stream {
						require.True(t, json.Valid([]byte(reply)), reply)
					}
					requireBilled(t, lab)

					status, reply = postHistory(t, gw, clientLabSyntheticAPIKey, path, strings.ReplaceAll(fmt.Sprintf(request[0], stream), `"read"`, `"other"`))
					require.Equal(t, http.StatusOK, status, reply)
					require.NotContains(t, reply, request[1], "a tool that was not offered stays text")
					requireBilled(t, lab)
				})
			}
		}
	}
}
