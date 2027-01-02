package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const loopedLines = 3000

var loopingWords = []string{"Now.", "Writing.", "Go.", "Let me write.", "OK.", "Here."}

// pikeway_loop_guard_scenario_test.go runs the loop checks through the assembled
// gateway, on native and converted routes of every client protocol.

// loopingUpstream repeats a few sentences until it is cancelled or has sent its limit.
type loopingUpstream struct {
	*httptest.Server
	asked, finished atomic.Int32
}

func newLoopingUpstream(t *testing.T) *loopingUpstream {
	t.Helper()
	up := &loopingUpstream{}
	up.Server = httptest.NewServer(http.HandlerFunc(up.serve))
	t.Cleanup(up.Close)
	return up
}

func (u *loopingUpstream) serve(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	u.asked.Add(1)
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(event string) { _, _ = fmt.Fprintf(w, "data: %s\n\n", event) }
	var first, delta, last []string
	switch {
	case strings.HasSuffix(r.URL.Path, "/messages"):
		first = []string{`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5-20250929","content":[],"usage":{"input_tokens":30,"output_tokens":1}}}`, `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`}
		delta = []string{`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":%s}}`}
		last = []string{`{"type":"content_block_stop","index":0}`, `{"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":9000}}`, `{"type":"message_stop"}`}
	case strings.HasSuffix(r.URL.Path, "/chat/completions"):
		delta = []string{`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"content":%s}}]}`}
		last = []string{`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"length"}],"usage":{"prompt_tokens":30,"completion_tokens":9000,"total_tokens":9030}}`, `[DONE]`}
	case strings.Contains(r.URL.Path, "enerateContent"):
		delta = []string{`{"candidates":[{"content":{"role":"model","parts":[{"text":%s}]}}],"usageMetadata":{"promptTokenCount":30,"candidatesTokenCount":5,"totalTokenCount":35}}`}
		last = []string{`{"candidates":[{"content":{"role":"model","parts":[{"text":"."}]},"finishReason":"MAX_TOKENS"}],"usageMetadata":{"promptTokenCount":30,"candidatesTokenCount":9000,"totalTokenCount":9030}}`}
	default:
		first = []string{`{"type":"response.created","response":{"id":"resp_1","object":"response","status":"in_progress","model":"gpt-5.4","output":[]}}`, `{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"in_progress","content":[]}}`, `{"type":"response.content_part.added","item_id":"msg_1","output_index":0,"content_index":0,"part":{"type":"output_text","text":""}}`}
		delta = []string{`{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":%s}`}
		last = []string{`{"type":"response.incomplete","response":{"id":"resp_1","object":"response","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"model":"gpt-5.4","output":[],"usage":{"input_tokens":30,"output_tokens":9000,"total_tokens":9030}}}`}
	}
	for _, event := range first {
		send(event)
	}
	for i := range loopedLines {
		if r.Context().Err() != nil {
			return
		}
		text, _ := json.Marshal(loopingWords[i%len(loopingWords)] + "\n\n")
		send(fmt.Sprintf(delta[0], text))
		_ = http.NewResponseController(w).Flush()
		if i%50 == 0 {
			time.Sleep(time.Millisecond) // lets a cancellation arrive
		}
	}
	for _, event := range last {
		send(event)
	}
	u.finished.Add(1)
}

func stopLoops(o *labOptions) { o.PikewayStopLoops = func(context.Context) bool { return true } }

// TestPikewayReplyLoopEndsEveryStream cuts the reply for the client, keeps the
// provider healthy, asks it once, and settles what it reported.
func TestPikewayReplyLoopEndsEveryStream(t *testing.T) {
	for _, target := range historyTargets() {
		switch target.name {
		case "openai_apikey", "openai_passthrough", "openai_oauth", "openai_chat", "anthropic_apikey", "anthropic_passthrough", "gemini":
		default:
			continue
		}
		for _, c := range hookEntries(target) {
			if !strings.HasSuffix(c.name, "stream") {
				continue
			}
			t.Run(target.name+"/"+c.name, func(t *testing.T) {
				up := newLoopingUpstream(t)
				lab, gw := newHistoryLab(t, &historyUpstream{Server: up.Server}, target, stopLoops)
				path := c.path
				if strings.HasPrefix(path, "/v1beta") {
					path += "?alt=sse"
				}
				status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, path, c.body)
				require.Equal(t, http.StatusOK, status)
				require.Contains(t, reply, "stuck in a loop")
				require.Less(t, strings.Count(reply, "Writing."), 120, "the reply goes on")
				tail := reply[strings.LastIndex(strings.TrimSpace(reply), "\n\n"):]
				require.Contains(t, tail, "stuck in a loop", "nothing follows the error")

				row := billed(t, lab)
				require.EqualValues(t, 1, up.asked.Load(), "the provider is asked once")
				require.Equal(t, 30, row.InputTokens)
				if target.name == "gemini" {
					require.Equal(t, 5, row.OutputTokens, "Gemini reports usage in every event, so reading stops with the client")
				} else {
					require.EqualValues(t, 1, up.finished.Load(), "usage arrives with the last event")
					require.Equal(t, 9000, row.OutputTokens)
				}
				if feedback := lab.FeedbackSnapshot(700); feedback.HasFeedback {
					require.Zero(t, feedback.ErrorRate)
				}
			})
		}
	}
}

// TestPikewayReplyLoopSwitchedOff delivers the same reply to its end.
func TestPikewayReplyLoopSwitchedOff(t *testing.T) {
	up := newLoopingUpstream(t)
	_, gw := newHistoryLab(t, &historyUpstream{Server: up.Server}, historyTargets()[0], func(o *labOptions) {
		o.PikewayStopLoops = func(context.Context) bool { return false }
	})
	_, reply := postHistory(t, gw, clientLabSyntheticAPIKey, "/v1/responses", `{"model":"gpt-5","stream":true,"input":"hi"}`)
	require.GreaterOrEqual(t, strings.Count(reply, "Writing."), loopedLines/len(loopingWords))
	require.EqualValues(t, 1, up.finished.Load())
}

// repeatedCalls writes a conversation with the same call and result n times.
func repeatedCalls(path string, n int, stream bool) string {
	var items []string
	add := func(format string, args ...any) { items = append(items, fmt.Sprintf(format, args...)) }
	for i := range n {
		switch path {
		case "/v1/messages":
			add(`{"role":"assistant","content":[{"type":"tool_use","id":"t%d","name":"read","input":{"path":"a"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"t%d","content":"same"}]}`, i, i)
		case "/v1/chat/completions":
			add(`{"role":"assistant","content":null,"tool_calls":[{"id":"t%d","type":"function","function":{"name":"read","arguments":"{\"path\":\"a\"}"}}]},{"role":"tool","tool_call_id":"t%d","content":"same"}`, i, i)
		case "/v1/responses":
			add(`{"type":"function_call","call_id":"t%d","name":"read","arguments":"{\"path\":\"a\"}"},{"type":"function_call_output","call_id":"t%d","output":"same"}`, i, i)
		default:
			add(`{"role":"model","parts":[{"functionCall":{"name":"read","args":{"path":"a"}}}]},{"role":"user","parts":[{"functionResponse":{"name":"read","response":{"output":"same"}}}]}`)
		}
	}
	all := strings.Join(items, ",")
	switch path {
	case "/v1/messages":
		return fmt.Sprintf(`{"model":"claude-sonnet-4-5","max_tokens":10,"stream":%t,"tools":[{"name":"read","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"go"},%s]}`, stream, all)
	case "/v1/chat/completions":
		return fmt.Sprintf(`{"model":"gpt-4o","stream":%t,"messages":[{"role":"user","content":"go"},%s]}`, stream, all)
	case "/v1/responses":
		return fmt.Sprintf(`{"model":"gpt-5","stream":%t,"input":[{"role":"user","content":"go"},%s]}`, stream, all)
	}
	return fmt.Sprintf(`{"contents":[{"role":"user","parts":[{"text":"go"}]},%s]}`, all)
}

// TestPikewayToolLoop reminds the model once and then answers without a provider.
func TestPikewayToolLoop(t *testing.T) {
	const note = "This tool call has now been made 8 times"
	for path, target := range map[string]string{
		"/v1/messages": "anthropic_apikey", "/v1/chat/completions": "openai_chat", "/v1/responses": "openai_apikey",
		"/v1beta/models/gemini-2.5-pro:generateContent": "gemini", "/v1beta/models/gemini-2.5-pro:streamGenerateContent": "gemini",
	} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprint(path, " ", stream), func(t *testing.T) {
				var chosen historyTarget
				for _, candidate := range historyTargets() {
					if candidate.name == target {
						chosen = candidate
					}
				}
				up := newHistoryUpstream(t)
				lab, gw := newHistoryLab(t, up, chosen, stopLoops)
				for turns, want := range map[int]string{7: "", 8: note} {
					status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, path, repeatedCalls(path, turns, stream))
					require.Equal(t, http.StatusOK, status, reply)
					sent := up.take()
					require.NotEmpty(t, sent)
					require.Equal(t, want != "", strings.Contains(sent, note))
					require.NotContains(t, reply, note, "the client does not see the reminder")
					billed(t, lab)
				}
				status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, path, repeatedCalls(path, 9, stream))
				require.Equal(t, http.StatusOK, status, reply)
				require.Contains(t, reply, "ran 9 times in a row")
				require.Empty(t, up.take(), "nothing is sent")
				require.Empty(t, lab.UsageLogs(), "nothing is charged")
				if !stream && !strings.Contains(path, "stream") {
					require.True(t, gjson.Valid(reply), reply)
				}
			})
		}
	}
}

// TestPikewayToolLoopOnWebSocket finds the loop across frames that carry only
// the newest results.
func TestPikewayToolLoopOnWebSocket(t *testing.T) {
	up := newHistoryUpstream(t)
	target := historyTargets()[3]
	_, gw := newHistoryLab(t, up, target, stopLoops)
	conn := dialHistory(t, gw, clientLabSyntheticAPIKey)
	ask := func(frame string) string {
		require.NoError(t, conn.Write(t.Context(), websocket.MessageText, historyFrame(frame)))
		return readHookTerminal(t, conn)
	}
	ask(repeatedCalls("/v1/responses", 7, true))
	require.NotContains(t, up.take(), "This tool call")
	event := ask(repeatedCalls("/v1/responses", 8, true))
	require.Equal(t, "response.completed", gjson.Get(event, "type").String(), event)
	require.Contains(t, up.take(), "This tool call has now been made 8 times")
	event = ask(repeatedCalls("/v1/responses", 9, true))
	require.Equal(t, "response.completed", gjson.Get(event, "type").String(), "the connection continues")
	require.Contains(t, up.take(), "This tool call has now been made 9 times")
}
