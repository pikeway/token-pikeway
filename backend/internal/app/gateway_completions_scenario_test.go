package app

import (
	"bufio"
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

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/sse"
	"github.com/TokenFlux/TokenRouter/internal/usage"
)

// gateway_completions_scenario_test.go sends legacy Completions and the
// equivalent Chat request through one real gateway. The upstream, the usage row
// and the charge must be the same; only the client representation differs.

// completionsReply is what one entry returned and what it cost.
type completionsReply struct {
	status      int
	contentType string
	body        string
	upstream    string // request body the provider received
	logs        []usage.UsageLog
	charges     []billing.UsageBillingCommand
}

// completionsLab sends requests of either entry to one scripted provider.
type completionsLab struct {
	*protocolLabRouter
	gateway *httptest.Server
	calls   atomic.Int32
	bodies  chan string
}

// completionsUpstream answers one provider call; body is what the gateway sent.
type completionsUpstream func(w http.ResponseWriter, r *http.Request, body string)

// newCompletionsLab grants the listed entries and serves every provider call
// with reply.
func newCompletionsLab(t *testing.T, kind string, allowed []protocol.ProtocolID, reply completionsUpstream) *completionsLab {
	t.Helper()
	lab := &completionsLab{bodies: make(chan string, 8)}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		lab.calls.Add(1)
		lab.bodies <- string(raw)
		reply(w, r, string(raw))
	}))
	t.Cleanup(upstream.Close)
	lab.protocolLabRouter = newProtocolLabRouter(t, labOptions{
		LocalTarget: upstream.URL, AllowedProtocols: allowed,
		Providers: []labProvider{makeLabProviderSpec(701, 0, upstream.URL, findLabProviderKind(kind))},
	})
	lab.gateway = httptest.NewServer(lab)
	t.Cleanup(lab.gateway.Close)
	return lab
}

// start sends one request and returns the open response.
func (l *completionsLab) start(ctx context.Context, t *testing.T, path, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.gateway.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+l.APIKey)
	req.Header.Set("Content-Type", "application/json")
	res, err := l.gateway.Client().Do(req)
	require.NoError(t, err)
	return res
}

// send runs one request to its end and takes its accounting records.
func (l *completionsLab) send(t *testing.T, path, body string) completionsReply {
	t.Helper()
	res := l.start(t.Context(), t, path, body)
	raw, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.NoError(t, res.Body.Close())
	out := completionsReply{status: res.StatusCode, contentType: res.Header.Get("Content-Type"), body: string(raw)}
	select {
	case out.upstream = <-l.bodies:
	default:
	}
	out.logs, out.charges = l.records()
	return out
}

// records returns and clears the settled usage and billing commands.
func (l *completionsLab) records() ([]usage.UsageLog, []billing.UsageBillingCommand) {
	logs := l.UsageLogs()
	l.settlements.mu.Lock()
	charges := append([]billing.UsageBillingCommand(nil), l.settlements.commands...)
	l.settlements.mu.Unlock()
	l.ResetUsageLogs()
	return logs, charges
}

// answerCompletions answers in the provider's own protocol, streaming when the
// gateway asked for a stream.
func answerCompletions(target protocol.ProtocolID, model, text string) completionsUpstream {
	return func(w http.ResponseWriter, _ *http.Request, body string) {
		if gjson.Get(body, "stream").Bool() {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, buildUpstreamTextSSE(target, model, "legacy", text))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		encoded, _ := json.Marshal(text)
		switch target {
		case protocol.ProtocolAnthropicMessages:
			_, _ = fmt.Fprintf(w, `{"id":"msg_legacy","type":"message","role":"assistant","model":%q,"content":[{"type":"text","text":%s}],"stop_reason":"end_turn","usage":{"input_tokens":24,"output_tokens":12}}`, model, encoded)
		case protocol.ProtocolOpenAIResponses:
			_, _ = fmt.Fprintf(w, `{"id":"resp_legacy","object":"response","created_at":1760000000,"status":"completed","model":%q,"output":[{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","annotations":[],"text":%s}]}],"usage":{"input_tokens":24,"output_tokens":12,"total_tokens":36}}`, model, encoded)
		default:
			_, _ = fmt.Fprintf(w, `{"id":"chatcmpl_legacy","object":"chat.completion","created":1760000000,"model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":24,"completion_tokens":12,"total_tokens":36}}`, model, encoded)
		}
	}
}

// assertCompletionsStream checks that a client stream holds only legacy chunks
// and ends with the done sentinel. It returns the text.
func assertCompletionsStream(t *testing.T, frames []sse.Frame) string {
	t.Helper()
	require.NotEmpty(t, frames)
	require.Equal(t, "[DONE]", string(frames[len(frames)-1].Data))
	var text strings.Builder
	finished := false
	for _, frame := range frames[:len(frames)-1] {
		require.Empty(t, frame.Event)
		chunk := gjson.ParseBytes(frame.Data)
		require.Equal(t, "text_completion", chunk.Get("object").String(), chunk.Raw)
		for _, choice := range chunk.Get("choices").Array() {
			require.False(t, choice.Get("delta").Exists(), chunk.Raw)
			require.Equal(t, gjson.String, choice.Get("text").Type, chunk.Raw)
			_, _ = text.WriteString(choice.Get("text").String())
			finished = finished || choice.Get("finish_reason").String() != ""
		}
	}
	require.True(t, finished, "stream has no finish_reason")
	return text.String()
}

// requireSameAccounting compares everything that decides or explains a charge.
func requireSameAccounting(t *testing.T, chat, legacy completionsReply) {
	t.Helper()
	require.Len(t, chat.logs, 1)
	require.Len(t, legacy.logs, 1)
	a, b := chat.logs[0], legacy.logs[0]
	require.Equal(t, "/v1/chat/completions", *a.InboundEndpoint)
	require.Equal(t, "/v1/completions", *b.InboundEndpoint)
	require.Equal(t, 24, b.InputTokens)
	require.Equal(t, 12, b.OutputTokens)
	require.Positive(t, b.ActualCost)
	facts := func(l usage.UsageLog) []any {
		return []any{l.UserID, l.BillingUserID, l.APIKeyID, l.ProviderID, l.Platform, l.Model, l.RequestedModel, l.UpstreamModel, l.UpstreamEndpoint, l.BillingMode, l.GroupID, l.InputTokens, l.OutputTokens, l.CacheReadTokens, l.CacheCreationTokens, l.InputCost, l.OutputCost, l.TotalCost, l.ActualCost, l.RateMultiplier, l.BillingType, l.RequestType, l.Stream}
	}
	require.Equal(t, facts(a), facts(b))
	require.Len(t, chat.charges, 1)
	require.Len(t, legacy.charges, 1)
	charge := func(c billing.UsageBillingCommand) billing.UsageBillingCommand {
		// These identify the request itself.
		c.RequestID, c.RequestFingerprint, c.RequestPayloadHash, c.HoldRequestID = "", "", "", ""
		return c
	}
	require.Equal(t, charge(chat.charges[0]), charge(legacy.charges[0]))
}

// TestCompletionsMatchesChat covers native Chat and converted providers, with and
// without streaming.
func TestCompletionsMatchesChat(t *testing.T) {
	const answer = "legacy <answer> & 答案"
	const prompt = "Say \\\"hi\\\"\\n"
	for _, kind := range []string{"openai_chat", "openai", "anthropic"} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%v", kind, stream), func(t *testing.T) {
				spec := findLabProviderKind(kind)
				lab := newCompletionsLab(t, kind, []protocol.ProtocolID{protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolOpenAICompletions}, answerCompletions(spec.upstreamProtocol, spec.upstreamModel, answer))
				params := fmt.Sprintf(`"model":"gpt-4o","max_tokens":64,"temperature":0.5,"stop":["END"],"stream":%v`, stream)
				if stream {
					params += `,"stream_options":{"include_usage":true}`
				}
				chat := lab.send(t, "/v1/chat/completions", fmt.Sprintf(`{%s,"messages":[{"role":"user","content":"%s"}]}`, params, prompt))
				legacy := lab.send(t, "/v1/completions", fmt.Sprintf(`{"prompt":"%s",%s,"echo":false,"suffix":null}`, prompt, params))
				require.Equal(t, http.StatusOK, chat.status, chat.body)
				require.Equal(t, http.StatusOK, legacy.status, legacy.body)
				require.JSONEq(t, chat.upstream, legacy.upstream)
				require.Equal(t, chat.contentType, legacy.contentType)
				requireSameAccounting(t, chat, legacy)

				if stream {
					frames, err := readAllSSEFrames([]byte(legacy.body))
					require.NoError(t, err)
					require.Equal(t, answer, assertCompletionsStream(t, frames))
					last := gjson.ParseBytes(frames[len(frames)-2].Data)
					require.EqualValues(t, 24, last.Get("usage.prompt_tokens").Int(), last.Raw)
					require.EqualValues(t, 12, last.Get("usage.completion_tokens").Int(), last.Raw)
					return
				}
				got, want := gjson.Parse(legacy.body), gjson.Parse(chat.body)
				require.True(t, gjson.Valid(legacy.body), legacy.body)
				require.Equal(t, "text_completion", got.Get("object").String())
				require.Equal(t, answer, got.Get("choices.0.text").String())
				require.False(t, got.Get("choices.0.message").Exists())
				require.Equal(t, want.Get("choices.0.finish_reason").Raw, got.Get("choices.0.finish_reason").Raw)
				require.Equal(t, want.Get("model").Raw, got.Get("model").Raw)
				require.JSONEq(t, want.Get("usage").Raw, got.Get("usage").Raw)
			})
		}
	}
}

// TestCompletionsAccess requires a separate grant in both directions, including
// for the alias without /v1. The default protocols of a new group do not have it.
func TestCompletionsAccess(t *testing.T) {
	const chat = `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`
	const legacy = `{"model":"gpt-4o","prompt":"hi"}`
	reply := func(w http.ResponseWriter, _ *http.Request, _ string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c","object":"chat.completion","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":24,"completion_tokens":12,"total_tokens":36}}`)
	}
	for _, tc := range []struct {
		name            string
		allowed         []protocol.ProtocolID
		allowed1, body1 string // accepted request
		denied2, body2  string // refused request
	}{
		{"default protocols", []protocol.ProtocolID{protocol.ProtocolAnthropicMessages, protocol.ProtocolOpenAIResponses, protocol.ProtocolOpenAIChatCompletions}, "/v1/chat/completions", chat, "/v1/completions", legacy},
		{"alias", []protocol.ProtocolID{protocol.ProtocolOpenAIChatCompletions}, "/chat/completions", chat, "/completions", legacy},
		{"completions only", []protocol.ProtocolID{protocol.ProtocolOpenAICompletions}, "/completions", legacy, "/v1/chat/completions", chat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lab := newCompletionsLab(t, "openai_chat", tc.allowed, reply)
			denied := lab.send(t, tc.denied2, tc.body2)
			require.Equal(t, http.StatusForbidden, denied.status, denied.body)
			require.Equal(t, "protocol_not_allowed", gjson.Get(denied.body, "error.code").String())
			require.Zero(t, lab.calls.Load())
			require.Empty(t, denied.logs)

			accepted := lab.send(t, tc.allowed1, tc.body1)
			require.Equal(t, http.StatusOK, accepted.status, accepted.body)
			require.Len(t, accepted.logs, 1)
		})
	}
}

// TestCompletionsRejectsUnsupported refuses parameters before any provider call
// or charge.
func TestCompletionsRejectsUnsupported(t *testing.T) {
	lab := newCompletionsLab(t, "openai_chat", []protocol.ProtocolID{protocol.ProtocolOpenAICompletions}, func(http.ResponseWriter, *http.Request, string) {})
	for name, tc := range map[string]struct{ body, message string }{
		"prompt array": {`{"model":"gpt-4o","prompt":["a","b"]}`, "prompt arrays"},
		"tokens":       {`{"model":"gpt-4o","prompt":[1,2]}`, "token arrays"},
		"empty":        {`{"model":"gpt-4o","prompt":""}`, "must not be empty"},
		"missing":      {`{"model":"gpt-4o"}`, "prompt is required"},
		"suffix":       {`{"model":"gpt-4o","prompt":"a","suffix":"z"}`, "suffix"},
		"echo":         {`{"model":"gpt-4o","prompt":"a","echo":true}`, "echo"},
		"logprobs":     {`{"model":"gpt-4o","prompt":"a","logprobs":1}`, "logprobs"},
		"best_of":      {`{"model":"gpt-4o","prompt":"a","best_of":3}`, "best_of"},
		"chat field":   {`{"model":"gpt-4o","prompt":"a","tools":[]}`, "tools"},
		"model":        {`{"prompt":"a"}`, "model is required"},
		"stream type":  {`{"model":"gpt-4o","prompt":"a","stream":"yes"}`, "stream"},
		"invalid json": {`{"model":"gpt-4o","prompt":`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := lab.send(t, "/v1/completions", tc.body)
			require.Equal(t, http.StatusBadRequest, got.status, got.body)
			require.Equal(t, "invalid_request_error", gjson.Get(got.body, "error.type").String(), got.body)
			require.Contains(t, gjson.Get(got.body, "error.message").String(), tc.message)
			require.Empty(t, got.logs)
			require.Empty(t, got.charges)
		})
	}
	require.Zero(t, lab.calls.Load())
}

// TestCompletionsUpstreamErrors returns the same error as Chat for a rejection
// and for a failure after the first text.
func TestCompletionsUpstreamErrors(t *testing.T) {
	allowed := []protocol.ProtocolID{protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolOpenAICompletions}
	for name, tc := range map[string]struct {
		status      int
		contentType string
		reply       string
		stream      bool
	}{
		"rejected":            {http.StatusBadRequest, "application/json", `{"error":{"message":"max_tokens is too large","type":"invalid_request_error"}}`, false},
		"rejected stream":     {http.StatusRequestEntityTooLarge, "application/json", `{"error":{"message":"Too large","type":"invalid_request_error"}}`, true},
		"unavailable":         {http.StatusBadGateway, "application/json", `{"error":{"message":"down","type":"server_error"}}`, false},
		"interrupted stream":  {http.StatusOK, "text/event-stream", `data: {"id":"c","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"part"},"finish_reason":null}]}` + "\n\n", true},
		"error inside stream": {http.StatusOK, "text/event-stream", `data: {"id":"c","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"part"},"finish_reason":null}]}` + "\n\n" + `data: {"error":{"message":"overloaded","type":"server_error"}}` + "\n\n", true},
	} {
		t.Run(name, func(t *testing.T) {
			lab := newCompletionsLab(t, "openai_chat", allowed, func(w http.ResponseWriter, _ *http.Request, _ string) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.reply)
			})
			chat := lab.send(t, "/v1/chat/completions", fmt.Sprintf(`{"model":"gpt-4o","stream":%v,"messages":[{"role":"user","content":"hi"}]}`, tc.stream))
			for len(lab.bodies) > 0 {
				<-lab.bodies
			}
			legacy := lab.send(t, "/v1/completions", fmt.Sprintf(`{"model":"gpt-4o","stream":%v,"prompt":"hi"}`, tc.stream))
			require.Equal(t, chat.status, legacy.status, legacy.body)
			require.Equal(t, chat.contentType, legacy.contentType)
			require.Len(t, legacy.logs, len(chat.logs))
			require.Len(t, legacy.charges, len(chat.charges))
			if tc.status != http.StatusOK {
				require.GreaterOrEqual(t, legacy.status, http.StatusBadRequest)
				require.Equal(t, gjson.Get(chat.body, "error.type").Raw, gjson.Get(legacy.body, "error.type").Raw)
				require.Equal(t, gjson.Get(chat.body, "error.message").Raw, gjson.Get(legacy.body, "error.message").Raw)
				return
			}
			want, err := readAllSSEFrames([]byte(chat.body))
			require.NoError(t, err)
			got, err := readAllSSEFrames([]byte(legacy.body))
			require.NoError(t, err)
			require.Len(t, got, len(want), "chat %s\nlegacy %s", chat.body, legacy.body)
			require.Equal(t, "part", gjson.GetBytes(got[0].Data, "choices.0.text").String())
			require.Contains(t, legacy.body, `"error"`)
			for i := range want {
				require.Equal(t, gjson.GetBytes(want[i].Data, "error.message").Raw, gjson.GetBytes(got[i].Data, "error.message").Raw)
			}
		})
	}
}

// TestCompletionsClientCancel leaves after the first text. The text arrives while
// the upstream is still open, and the upstream exchange and accounting end the
// same way as for Chat.
func TestCompletionsClientCancel(t *testing.T) {
	ended := make(chan struct{}, 2)
	lab := newCompletionsLab(t, "openai_chat", []protocol.ProtocolID{protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolOpenAICompletions}, func(w http.ResponseWriter, r *http.Request, _ string) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"id":"c","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"first"},"finish_reason":null}],"usage":{"prompt_tokens":24,"completion_tokens":1,"total_tokens":25}}`+"\n\n")
		_ = http.NewResponseController(w).Flush()
		select {
		case <-r.Context().Done():
			ended <- struct{}{}
		case <-time.After(20 * time.Second):
			t.Error("upstream request outlived the client")
		}
	})
	leave := func(path, body, field string) int {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		res := lab.start(ctx, t, path, body)
		lines := bufio.NewScanner(res.Body)
		first := ""
		for first == "" && lines.Scan() {
			if data, ok := strings.CutPrefix(lines.Text(), "data:"); ok {
				first = gjson.Get(data, field).String()
			}
		}
		require.Equal(t, "first", first)
		cancel()
		_ = res.Body.Close()
		select {
		case <-ended:
		case <-time.After(15 * time.Second):
			t.Fatal("upstream request was not canceled")
		}
		// Settlement of a canceled stream follows the end of the exchange.
		time.Sleep(500 * time.Millisecond)
		logs, charges := lab.records()
		require.Len(t, charges, len(logs))
		return len(logs)
	}
	chat := leave("/v1/chat/completions", `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`, "choices.0.delta.content")
	legacy := leave("/v1/completions", `{"model":"gpt-4o","stream":true,"prompt":"hi"}`, "choices.0.text")
	require.Equal(t, chat, legacy)
}
