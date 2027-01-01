package app

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/anthropic"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// gateway_history_reference_scenario_test.go drives references to stored upstream
// history through the assembled gateway with two users who share one upstream
// account. It covers session/history_reference.go, session/history_delivery.go,
// httpapi/history_reference.go, httpapi/history_writer.go and their callers in
// conversation/httpapi, counting/httpapi and gateway/ws.

// historyUpstream answers every text wire format with a minimal success and
// numbers its response and message IDs.
type historyUpstream struct {
	*httptest.Server
	reply string // replaces every HTTP answer when set

	mu     sync.Mutex // protects bodies
	bodies []string   // request bodies and frames since the last take
	served int        // requests answered so far
}

// historyTarget is one kind of upstream account behind the shared gateway.
type historyTarget struct {
	name     string
	platform string
	typ      string
	model    string
	protos   []protocol.ProtocolID
	extra    map[string]any
	creds    map[string]any
}

// historyCase is one request that names stored history.
type historyCase struct {
	name string
	path string
	body string
	code string // expected OpenAI error code
}

// newHistoryUpstream starts an upstream that is closed with the test.
func newHistoryUpstream(t *testing.T) *historyUpstream {
	t.Helper()
	up := &historyUpstream{}
	up.Server = httptest.NewServer(http.HandlerFunc(up.serve))
	t.Cleanup(up.Close)
	return up
}

// record keeps body and returns the number of requests answered so far.
func (u *historyUpstream) record(body []byte) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.served++
	u.bodies = append(u.bodies, string(body))
	return u.served
}

// take returns everything sent upstream since the previous call.
func (u *historyUpstream) take() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	sent := strings.Join(u.bodies, "\n")
	u.bodies = nil
	return sent
}

// serve answers in the wire format of the requested route.
func (u *historyUpstream) serve(w http.ResponseWriter, r *http.Request) {
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		for {
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			n := u.record(data)
			if gjson.GetBytes(data, "type").String() != "response.create" {
				continue
			}
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(fmt.Sprintf(`{"type":"response.completed","response":{"id":"resp_up_%d","object":"response","status":"completed","model":"gpt-5.4","output":[{"type":"message","id":"msg_up_%d","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}}`, n, n)))
		}
	}
	body, _ := io.ReadAll(r.Body)
	n := u.record(body)
	if u.reply != "" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, u.reply)
		return
	}
	stream := gjson.GetBytes(body, "stream").Bool() || strings.Contains(r.URL.Path, "stream")
	reply := func(js string, sse string) {
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, sse)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, js)
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/input_tokens"):
		stream = false
		reply(`{"object":"response.input_tokens","input_tokens":3}`, "")
	case strings.HasSuffix(r.URL.Path, "/count_tokens"):
		stream = false
		reply(`{"input_tokens":3}`, "")
	case strings.HasSuffix(r.URL.Path, "/messages"):
		id := fmt.Sprintf("msg_up_%d", n)
		reply(`{"id":"`+id+`","type":"message","role":"assistant","model":"claude-sonnet-4-5-20250929","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`,
			buildUpstreamTextSSE(protocol.ProtocolAnthropicMessages, "claude-sonnet-4-5-20250929", id, "ok"))
	case strings.HasSuffix(r.URL.Path, "/chat/completions"):
		reply(`{"id":"chatcmpl_1","object":"chat.completion","created":1,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`,
			buildUpstreamTextSSE(protocol.ProtocolOpenAIChatCompletions, "gpt-4o", "c1", "ok"))
	case strings.Contains(r.URL.Path, "enerateContent"):
		reply(`{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5}}`,
			buildUpstreamTextSSE(protocol.ProtocolGeminiGenerateContent, "gemini-2.5-pro", "g1", "ok"))
	default:
		resp := fmt.Sprintf(`{"id":"resp_up_%d","object":"response","created_at":1,"status":"completed","model":"gpt-5.4","output":[{"type":"message","id":"msg_up_%d","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ok","annotations":[]}]}],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}`, n, n)
		reply(resp, `event: response.completed`+"\n"+`data: {"type":"response.completed","sequence_number":0,"response":`+resp+"}\n\n")
	}
}

// historyTargets lists native, passthrough, OAuth and converted accounts.
func historyTargets() []historyTarget {
	resp := []protocol.ProtocolID{protocol.ProtocolOpenAIResponses, protocol.ProtocolResponsesCompact}
	ws := []protocol.ProtocolID{protocol.ProtocolResponsesWebSocket, protocol.ProtocolOpenAIResponses}
	msg := []protocol.ProtocolID{protocol.ProtocolAnthropicMessages}
	cont := map[string]any{"openai_responses_continuation_supported": true}
	return []historyTarget{
		{name: "openai_apikey", platform: capability.PlatformOpenAI, typ: capability.ProviderTypeAPIKey, model: "gpt-5.4", protos: resp, extra: cont},
		{name: "openai_passthrough", platform: capability.PlatformOpenAI, typ: capability.ProviderTypeAPIKey, model: "gpt-5.4", protos: resp, extra: map[string]any{"openai_responses_continuation_supported": true, "openai_passthrough": true}},
		{name: "openai_oauth", platform: capability.PlatformOpenAI, typ: capability.ProviderTypeOAuth, model: "gpt-5.4", protos: resp, extra: map[string]any{"openai_oauth_responses_websockets_v2_mode": "off"}, creds: map[string]any{"chatgpt_account_id": "acct"}},
		{name: "openai_ws_dedicated", platform: capability.PlatformOpenAI, typ: capability.ProviderTypeAPIKey, model: "gpt-5.4", protos: ws, extra: map[string]any{"openai_responses_continuation_supported": true, "openai_apikey_responses_websockets_v2_enabled": true, "responses_ws_connection_mode": "per_session"}},
		{name: "openai_ws_pooled", platform: capability.PlatformOpenAI, typ: capability.ProviderTypeAPIKey, model: "gpt-5.4", protos: ws, extra: map[string]any{"openai_responses_continuation_supported": true, "openai_apikey_responses_websockets_v2_enabled": true, "responses_ws_connection_mode": "pooled"}},
		{name: "openai_chat", platform: capability.PlatformOpenAI, typ: capability.ProviderTypeAPIKey, model: "gpt-4o", protos: []protocol.ProtocolID{protocol.ProtocolOpenAIChatCompletions}, extra: map[string]any{"openai_text_route_mode": "force_chat_completions"}},
		{name: "anthropic_apikey", platform: capability.PlatformAnthropic, typ: capability.ProviderTypeAPIKey, model: "claude-sonnet-4-5-20250929", protos: msg},
		{name: "anthropic_passthrough", platform: capability.PlatformAnthropic, typ: capability.ProviderTypeAPIKey, model: "claude-sonnet-4-5-20250929", protos: msg, extra: map[string]any{"anthropic_passthrough": true}},
		{name: "anthropic_oauth", platform: capability.PlatformAnthropic, typ: capability.ProviderTypeOAuth, model: "claude-sonnet-4-5-20250929", protos: msg},
		{name: "gemini", platform: capability.PlatformGemini, typ: capability.ProviderTypeAPIKey, model: "gemini-2.5-pro", protos: []protocol.ProtocolID{protocol.ProtocolGeminiGenerateContent}},
	}
}

// newHistoryLab serves target to every client protocol.
func newHistoryLab(t *testing.T, up *historyUpstream, target historyTarget, adjust ...func(*labOptions)) (*protocolLabRouter, *httptest.Server) {
	t.Helper()
	mapping := map[string]string{}
	for _, m := range []string{"gpt-5", "gpt-5.4", "gpt-4o", "claude-sonnet-4-5", "gemini-2.5-pro"} {
		mapping[m] = target.model
	}
	all := []protocol.ProtocolID{protocol.ProtocolAnthropicMessages, protocol.ProtocolOpenAIResponses, protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolGeminiGenerateContent, protocol.ProtocolResponsesWebSocket, protocol.ProtocolResponsesCompact, protocol.ProtocolOpenAICompletions}
	options := labOptions{
		Providers:        []labProvider{{ID: 700, Platform: target.platform, Type: target.typ, BaseURL: up.URL, Models: []string{target.model}, ModelMapping: mapping, EnabledProtocols: target.protos, Extra: target.extra, Credentials: target.creds}},
		AllowedProtocols: all,
		HostOverrides:    map[string]string{"chatgpt.com": up.URL, "api.anthropic.com": up.URL},
	}
	for _, change := range adjust {
		change(&options)
	}
	lab := newProtocolLabRouter(t, options)
	gw := httptest.NewServer(lab)
	t.Cleanup(gw.Close)
	return lab, gw
}

// postHistory sends body under key and returns the client's status and answer.
func postHistory(t *testing.T, gw *httptest.Server, key, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, gw.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("anthropic-beta", "message-threads-2026-08-12")
	return doHistory(t, gw, req)
}

// doHistory sends req and returns the client's status and answer.
func doHistory(t *testing.T, gw *httptest.Server, req *http.Request) (int, string) {
	t.Helper()
	resp, err := gw.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(raw)
}

// dialHistory opens a Responses WebSocket under key.
func dialHistory(t *testing.T, gw *httptest.Server, key string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(gw.URL, "http")+"/v1/responses", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + key}},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

// historyFrame turns a Responses body into a WebSocket request.
func historyFrame(body string) []byte {
	return []byte(`{"type":"response.create",` + strings.TrimPrefix(body, "{"))
}

// requireHistoryClose checks a rejected frame's close status and reason.
func requireHistoryClose(t *testing.T, err error, reason string) {
	t.Helper()
	var closed websocket.CloseError
	require.ErrorAs(t, err, &closed)
	require.Equal(t, websocket.StatusPolicyViolation, closed.Code)
	require.Contains(t, closed.Reason, reason)
}

// responsesHistoryCases returns every Responses reference with an unowned ID.
// The path is left to the caller.
func responsesHistoryCases() []historyCase {
	const user = `{"type":"message","role":"user","content":"hi"}`
	const state = "unsupported_response_state"
	return []historyCase{
		{name: "conversation string", body: `{"model":"gpt-5","input":"hi","conversation":"conv_victim"}`, code: state},
		{name: "conversation object", body: `{"model":"gpt-5","input":"hi","conversation":{"id":"conv_victim"}}`, code: state},
		{name: "item reference", body: `{"model":"gpt-5","input":[{"type":"item_reference","id":"msg_victim"},` + user + `]}`, code: state},
		{name: "item reference without type", body: `{"model":"gpt-5","input":[{"id":"msg_victim"},` + user + `]}`, code: state},
		{name: "tool call reference", body: `{"model":"gpt-5","input":[{"type":"item_reference","id":"fc_victim"},{"type":"function_call_output","call_id":"call_victim","output":"x"}]}`, code: state},
		{name: "stateless item reference", body: `{"model":"gpt-5","store":false,"input":[{"type":"item_reference","id":"msg_victim"},` + user + `]}`, code: state},
		{name: "image by ID", body: `{"model":"gpt-5","input":[{"type":"image_generation_call","id":"ig_victim"},` + user + `]}`, code: state},
		{name: "previous response", body: `{"model":"gpt-5","input":"hi","previous_response_id":"resp_victim"}`},
	}
}

// TestHistoryReferencesFromOthersStayLocal sends unowned references through each
// HTTP entry to each kind of account. The client gets its own protocol's error,
// and neither the upstream, the usage log nor provider health sees the request.
func TestHistoryReferencesFromOthersStayLocal(t *testing.T) {
	var cases []historyCase
	for _, path := range []string{"/v1/responses", "/v1/responses/compact", "/v1/responses/input_tokens"} {
		for _, c := range responsesHistoryCases() {
			if strings.HasSuffix(path, "/compact") && strings.HasPrefix(c.name, "conversation") {
				continue // compaction builds its own body without the field
			}
			c.path = path
			cases = append(cases, c)
		}
	}
	const chat = `{"model":"gpt-4o","input":[{"role":"user","content":"hi"}`
	cases = append(cases,
		historyCase{name: "conversation", path: "/v1/chat/completions", body: chat + `],"conversation":"conv_victim"}`, code: "unsupported_response_state"},
		historyCase{name: "item reference", path: "/v1/chat/completions", body: chat + `,{"type":"item_reference","id":"msg_victim"}]}`, code: "unsupported_response_state"},
		historyCase{name: "previous response", path: "/v1/chat/completions", body: `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"previous_response_id":"resp_victim"}`, code: "unsupported_response_state"},
	)
	for _, field := range []string{"conversation", "conversation_id", "previous_response_id"} {
		cases = append(cases, historyCase{name: field, path: "/v1/completions", body: `{"model":"gpt-4o","prompt":"hi","` + field + `":"victim"}`})
	}
	const message = `{"model":"claude-sonnet-4-5","max_tokens":10,"messages":[{"role":"user","content":"hi"}],`
	for _, path := range []string{"/v1/messages", "/v1/messages/count_tokens"} {
		cases = append(cases,
			historyCase{name: "thread", path: path, body: message + `"thread":{"type":"continue","previous_message_id":"msg_victim"}}`},
			historyCase{name: "previous message", path: path, body: message + `"previous_message_id":"msg_victim"}`},
			historyCase{name: "previous response", path: path, body: message + `"previous_response_id":"resp_victim"}`},
		)
	}
	for _, target := range historyTargets() {
		t.Run(target.name, func(t *testing.T) {
			up := newHistoryUpstream(t)
			lab, gw := newHistoryLab(t, up, target)
			for _, c := range cases {
				t.Run(c.path+"/"+c.name, func(t *testing.T) {
					status, reply := postHistory(t, gw, labOtherUserAPIKey, c.path, c.body)
					require.Empty(t, up.take())
					require.NotContains(t, reply, "victim")
					if strings.Contains(c.body, "previous_message_id") {
						require.Equal(t, http.StatusNotFound, status, reply)
						require.Equal(t, "thread_not_found", gjson.Get(reply, "error.details.error_code").String())
						return
					}
					require.Equal(t, http.StatusBadRequest, status, reply)
					require.Equal(t, "invalid_request_error", gjson.Get(reply, "error.type").String())
					if strings.HasPrefix(c.path, "/v1/messages") {
						require.Equal(t, "error", gjson.Get(reply, "type").String())
					}
					if c.code != "" {
						require.Equal(t, c.code, gjson.Get(reply, "error.code").String())
					}
				})
			}
			require.Empty(t, lab.UsageLogs())
			require.False(t, lab.FeedbackSnapshot(700).HasFeedback)
		})
	}
}

// TestHistoryHintsAreNotForwarded sends conversation identifiers that clients
// use only to name their session, and reasoning that is replayed by ID beside
// its answer. The request succeeds without them.
func TestHistoryHintsAreNotForwarded(t *testing.T) {
	const reasoning = `{"model":"gpt-5","input":[{"type":"message","role":"user","content":"hi"},{"type":"reasoning","id":"rs_victim","summary":[]},{"type":"message","role":"assistant","content":"yes"},{"type":"message","role":"user","content":"more"}]}`
	cases := []historyCase{
		{name: "responses", path: "/v1/responses", body: `{"model":"gpt-5","input":"hi","conversation_id":"conv_victim"}`},
		{name: "responses reasoning", path: "/v1/responses", body: reasoning},
		{name: "compact reasoning", path: "/v1/responses/compact", body: reasoning},
		{name: "input tokens reasoning", path: "/v1/responses/input_tokens", body: reasoning},
		{name: "compact", path: "/v1/responses/compact", body: `{"model":"gpt-5","input":"hi","conversation":"conv_victim","conversation_id":"conv_victim"}`},
		{name: "input tokens", path: "/v1/responses/input_tokens", body: `{"model":"gpt-5","input":"hi","conversation_id":"conv_victim"}`},
		{name: "chat", path: "/v1/chat/completions", body: `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"conversation":"conv_victim","conversation_id":"conv_victim"}`},
		{name: "messages", path: "/v1/messages", body: `{"model":"claude-sonnet-4-5","max_tokens":10,"messages":[{"role":"user","content":"hi"}],"conversation":"conv_victim","conversation_id":"conv_victim"}`},
	}
	for _, target := range historyTargets() {
		up := newHistoryUpstream(t)
		_, gw := newHistoryLab(t, up, target)
		for _, c := range cases {
			if strings.HasSuffix(c.path, "/compact") && !slices.Contains(target.protos, protocol.ProtocolResponsesCompact) {
				continue
			}
			if strings.HasSuffix(c.path, "/input_tokens") && target.platform != capability.PlatformOpenAI {
				continue // other accounts have no Responses token counter
			}
			t.Run(target.name+"/"+c.name, func(t *testing.T) {
				status, reply := postHistory(t, gw, labOtherUserAPIKey, c.path, c.body)
				require.Equal(t, http.StatusOK, status, reply)
				require.NotContains(t, up.take(), "_victim")
			})
		}
	}
}

// TestHistoryReferencesFollowTheUser creates a stored response and refers to it
// from the same user's second key and from another user. The other user's answer
// equals the one for an identifier that does not exist.
func TestHistoryReferencesFollowTheUser(t *testing.T) {
	for _, target := range historyTargets()[:5] {
		t.Run(target.name, func(t *testing.T) {
			up := newHistoryUpstream(t)
			_, gw := newHistoryLab(t, up, target)
			for _, stream := range []string{"false", "true"} {
				status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, "/v1/responses", `{"model":"gpt-5","stream":`+stream+`,"input":"hi"}`)
				require.Equal(t, http.StatusOK, status, reply)
				item := regexp.MustCompile(`(?:msg_)+up_\d+`).FindString(reply)
				require.NotEmpty(t, item, reply)
				body := `{"model":"gpt-5","input":[{"type":"item_reference","id":"` + item + `"},{"type":"message","role":"user","content":"more"}]}`
				up.take()

				status, reply = postHistory(t, gw, labSecondAPIKey, "/v1/responses", body)
				require.Equal(t, http.StatusOK, status, reply)
				require.Contains(t, up.take(), item)

				foreignStatus, foreign := postHistory(t, gw, labOtherUserAPIKey, "/v1/responses", body)
				unknownStatus, unknown := postHistory(t, gw, labOtherUserAPIKey, "/v1/responses", strings.ReplaceAll(body, item, "msg_unknown"))
				require.Equal(t, http.StatusBadRequest, foreignStatus)
				require.Equal(t, unknownStatus, foreignStatus)
				require.JSONEq(t, unknown, foreign)
				require.Empty(t, up.take())
			}
		})
	}
}

// TestAnthropicThreadsFollowTheUser continues a Messages thread from the same
// user's second key and from another user, for messages and token counts.
func TestAnthropicThreadsFollowTheUser(t *testing.T) {
	const head = `{"model":"claude-sonnet-4-5","max_tokens":10,"messages":[{"role":"user","content":"hi"}],`
	for _, target := range historyTargets() {
		if target.platform != capability.PlatformAnthropic {
			continue
		}
		t.Run(target.name, func(t *testing.T) {
			up := newHistoryUpstream(t)
			_, gw := newHistoryLab(t, up, target)
			for _, stream := range []string{"false", "true"} {
				status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, "/v1/messages", head+`"stream":`+stream+`,"thread":{"type":"create"}}`)
				require.Equal(t, http.StatusOK, status, reply)
				id := regexp.MustCompile(`(?:msg_)+up_\d+`).FindString(reply)
				require.NotEmpty(t, id, reply)
				body := head + `"thread":{"type":"continue","previous_message_id":"` + id + `"}}`
				up.take()
				for _, path := range []string{"/v1/messages", "/v1/messages/count_tokens"} {
					status, reply = postHistory(t, gw, labSecondAPIKey, path, body)
					require.Equal(t, http.StatusOK, status, reply)
					require.Contains(t, up.take(), id)

					status, reply = postHistory(t, gw, labOtherUserAPIKey, path, body)
					require.Equal(t, http.StatusNotFound, status, reply)
					require.JSONEq(t, anthropic.ThreadNotFoundBody, reply)
					require.Empty(t, up.take())
				}
			}
		})
	}
}

// TestAnthropicThreadsNeedAnAnthropicUpstream continues the user's own thread on
// providers that receive a converted request. They cannot read the thread, so the
// client is told to resend its history and nothing is sent, billed or blamed on
// the provider.
func TestAnthropicThreadsNeedAnAnthropicUpstream(t *testing.T) {
	const head = `{"model":"claude-sonnet-4-5","max_tokens":10,"messages":[{"role":"user","content":"hi"}],`
	for _, target := range historyTargets() {
		if target.platform == capability.PlatformAnthropic || slices.Contains(target.protos, protocol.ProtocolResponsesWebSocket) {
			continue
		}
		t.Run(target.name, func(t *testing.T) {
			up := newHistoryUpstream(t)
			lab, gw := newHistoryLab(t, up, target)
			status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, "/v1/messages", head+`"thread":{"type":"create"}}`)
			require.Equal(t, http.StatusOK, status, reply)
			id := gjson.Get(reply, "id").String()
			require.NotEmpty(t, id, reply)
			up.take()
			billed := len(lab.UsageLogs())
			for _, reference := range []string{`"thread":{"type":"continue","previous_message_id":"` + id + `"}}`, `"previous_message_id":"` + id + `"}`} {
				for _, path := range []string{"/v1/messages", "/v1/messages/count_tokens"} {
					for _, stream := range []string{"false", "true"} {
						status, reply = postHistory(t, gw, clientLabSyntheticAPIKey, path, head+`"stream":`+stream+`,`+reference)
						require.Equal(t, http.StatusNotFound, status, reply)
						require.JSONEq(t, anthropic.ThreadNotFoundBody, reply)
					}
				}
			}
			require.Empty(t, up.take())
			require.Len(t, lab.UsageLogs(), billed)

			status, reply = postHistory(t, gw, clientLabSyntheticAPIKey, "/v1/messages", head+`"thread":{"type":"create"}}`)
			require.Equal(t, http.StatusOK, status, reply)
		})
	}
}

// TestDiagnosticsMessageIDIsForwarded keeps Messages cache diagnostics working:
// their previous_message_id compares cache prefixes and loads no history.
func TestDiagnosticsMessageIDIsForwarded(t *testing.T) {
	for _, target := range historyTargets() {
		if target.platform != capability.PlatformAnthropic {
			continue
		}
		t.Run(target.name, func(t *testing.T) {
			up := newHistoryUpstream(t)
			_, gw := newHistoryLab(t, up, target)
			status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, "/v1/messages", `{"model":"claude-sonnet-4-5","max_tokens":10,"messages":[{"role":"user","content":"hi"}],"diagnostics":{"previous_message_id":"msg_earlier"}}`)
			require.Equal(t, http.StatusOK, status, reply)
			require.Equal(t, "msg_earlier", gjson.Get(up.take(), "diagnostics.previous_message_id").String())
		})
	}
}

// TestWebSocketHistoryReferencesFromOthersStayLocal sends unowned references as
// the first and as a later frame. Both close the connection before the frame
// reaches the upstream.
func TestWebSocketHistoryReferencesFromOthersStayLocal(t *testing.T) {
	for _, target := range historyTargets()[:5] {
		up := newHistoryUpstream(t)
		_, gw := newHistoryLab(t, up, target)
		for _, c := range responsesHistoryCases() {
			for _, later := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/later=%t", target.name, c.name, later), func(t *testing.T) {
					conn := dialHistory(t, gw, labOtherUserAPIKey)
					if later {
						_, err := sendAndReadStage5WSTurn(t.Context(), conn, historyFrame(`{"model":"gpt-5","input":"first"}`))
						require.NoError(t, err)
					}
					up.take()
					_, err := sendAndReadStage5WSTurn(t.Context(), conn, historyFrame(c.body))
					requireHistoryClose(t, err, "not ")
					require.Empty(t, up.take())
				})
			}
		}
	}
}

// TestWebSocketAuxiliaryEventsAreChecked sends a reference in an event that a
// dedicated relay forwards without starting a turn.
func TestWebSocketAuxiliaryEventsAreChecked(t *testing.T) {
	target := historyTargets()[3]
	up := newHistoryUpstream(t)
	_, gw := newHistoryLab(t, up, target)
	conn := dialHistory(t, gw, labOtherUserAPIKey)
	_, err := sendAndReadStage5WSTurn(t.Context(), conn, historyFrame(`{"model":"gpt-5","input":"first"}`))
	require.NoError(t, err)
	up.take()
	_, err = sendAndReadStage5WSTurn(t.Context(), conn, []byte(`{"type":"session.update","previous_response_id":"resp_victim"}`))
	requireHistoryClose(t, err, "previous_response_id is not available for this user")
	require.Empty(t, up.take())
}

// TestWebSocketHistoryOfTheSameUser refers to an unstored answer on its own
// connection, which needs no record, and to a stored one from HTTP and from a
// second connection.
func TestWebSocketHistoryOfTheSameUser(t *testing.T) {
	next := func(item string) string {
		return `{"model":"gpt-5","store":false,"input":[{"type":"item_reference","id":"` + item + `"},{"type":"message","role":"user","content":"more"}]}`
	}
	for _, target := range historyTargets()[2:5] {
		t.Run(target.name, func(t *testing.T) {
			up := newHistoryUpstream(t)
			_, gw := newHistoryLab(t, up, target)
			turn := func(conn *websocket.Conn, body string) string {
				events, err := sendAndReadStage5WSTurn(t.Context(), conn, historyFrame(body))
				require.NoError(t, err)
				return gjson.GetBytes(events[len(events)-1], "response.output.0.id").String()
			}
			conn := dialHistory(t, gw, clientLabSyntheticAPIKey)
			unstored := turn(conn, `{"model":"gpt-5","store":false,"input":"hi"}`)
			require.NotEmpty(t, unstored)
			up.take()
			turn(conn, next(unstored))
			require.Contains(t, up.take(), unstored)

			elsewhere := dialHistory(t, gw, labSecondAPIKey)
			_, err := sendAndReadStage5WSTurn(t.Context(), elsewhere, historyFrame(next(unstored)))
			requireHistoryClose(t, err, "item_reference is not available for this user")

			stored := turn(conn, `{"model":"gpt-5","input":"hi"}`)
			up.take()
			turn(dialHistory(t, gw, labSecondAPIKey), next(stored))
			require.Contains(t, up.take(), stored)
			status, reply := postHistory(t, gw, labSecondAPIKey, "/v1/responses", next(stored))
			require.Equal(t, http.StatusOK, status, reply)
			require.Contains(t, up.take(), stored)
		})
	}
}
