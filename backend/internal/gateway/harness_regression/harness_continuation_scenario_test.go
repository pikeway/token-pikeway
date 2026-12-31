package harness_regression

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/compat"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/responses"
	"github.com/TokenFlux/TokenRouter/internal/gateway/session"
	sessiontest "github.com/TokenFlux/TokenRouter/internal/gateway/session/testkit"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/convert"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	upstreampkg "github.com/TokenFlux/TokenRouter/internal/upstream"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// harness_continuation_scenario_test.go covers gateway/session/content_affinity.go,
// compaction_affinity.go and compat_responses.go, gateway/httpapi/compact_affinity.go
// and gateway/provider/responses/converted.go (capabilities 7 and 8, bugs 1 and 9).

// codexProvider runs converted Messages requests against a scripted Codex
// upstream with the real continuation stores. The embedded nil interface makes
// any port the scenario does not expect fail loudly.
type codexProvider struct {
	responses.ConvertedResponsesPorts
	t        *testing.T
	apiKeyID int64
	turns    *session.CompatResponses
	prompts  *session.AnthropicPromptCache
	session  session.SessionInfo // of the current request
	sent     []sentTurn
	reply    *httptest.ResponseRecorder
}

// sentTurn is what the upstream received for one request.
type sentTurn struct {
	state string // x-codex-turn-state
	body  []byte
}

func (p *codexProvider) ConversionPlan(string, string) responses.ConversionPlan {
	return responses.ConversionPlan{BillingModel: "gpt-5.4", UpstreamModel: "gpt-5.4", APIKeyID: p.apiKeyID}
}

func (p *codexProvider) ApplyConvertedTier(_ context.Context, _ protocol.ProtocolID, _ string, body []byte) ([]byte, error) {
	return body, nil
}

func (p *codexProvider) ConvertedCredential(context.Context, protocol.ProtocolID, bool) (string, error) {
	return "test-token", nil
}

func (p *codexProvider) BuildConverted(ctx context.Context, body []byte, _, _, _ string, _ bool) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, http.MethodPost, "https://upstream.invalid/responses", strings.NewReader(string(body)))
}

// DispatchResponses records the request and answers with turn state "state-N",
// where N counts the requests from zero.
func (p *codexProvider) DispatchResponses(_ context.Context, req *http.Request, _ bool) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	require.NoError(p.t, err)
	state := "state-" + string(rune('0'+len(p.sent)))
	p.sent = append(p.sent, sentTurn{state: req.Header.Get("X-Codex-Turn-State"), body: body})
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}, "X-Codex-Turn-State": {state}},
		Body: io.NopCloser(strings.NewReader(`data: {"type":"response.completed","response":{"id":"resp_1","object":"response","model":"gpt-5.4","status":"completed",` +
			`"output":[{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":5,"output_tokens":2,"total_tokens":7}}}` + "\n\n")),
	}, nil
}

func (p *codexProvider) ResolveResponsesDialect(_ string, body []byte) (ir.Dialect, error) {
	return gpt("gpt-5.4").dialect(p.t, messagesProtocol, body), nil
}

func (p *codexProvider) TurnState(_ context.Context, key string) string {
	return p.turns.TurnState(session.CompatResponseKey(1, p.apiKeyID, key))
}

func (p *codexProvider) BindTurnState(_ context.Context, key, state string) {
	p.turns.BindTurnState(session.CompatResponseKey(1, p.apiKeyID, key), state)
}

func (p *codexProvider) FindDigestKey(key int64, chain string) (string, string) {
	return p.prompts.Find(1, key, chain)
}

func (p *codexProvider) BindDigestKey(key int64, chain, promptKey, matched string) {
	p.prompts.Bind(1, key, chain, promptKey, matched, time.Hour)
}

func (p *codexProvider) Sink() upstreampkg.OutputSink {
	c, _ := gin.CreateTestContext(p.reply)
	return gatewayhttp.ResponseSink{Writer: c.Writer}
}

func (p *codexProvider) ConvertedResponseOptions(*http.Response, protocol.ProtocolID, string, string, string, int) openai.ConvertedResponseOptions {
	return openai.ConvertedResponseOptions{}
}

func (p *codexProvider) SourceError(_ protocol.ProtocolID, status int, _, message string) {
	p.t.Errorf("rejected with %d: %s", status, message)
}

func (p *codexProvider) ForcedInstructions(map[string]any, string, responses.TemplateData) (bool, error) {
	return false, nil
}

func (p *codexProvider) StateIdentity() string {
	id, _ := p.session.ForPurpose(session.StateAccess)
	return id
}

func (p *codexProvider) MessagesEffortValue(_, _, converted string) string { return converted }
func (p *codexProvider) ToolNameReverse(map[string]string)                 {}
func (p *codexProvider) CyberPolicy() bool                                 { return false }
func (p *codexProvider) ResolvedServiceTier(tier *string) *string          { return tier }
func (p *codexProvider) UpdateCodexUsage(context.Context, http.Header)     {}

func newCodexProvider(t *testing.T) *codexProvider {
	return &codexProvider{t: t, apiKeyID: 7, turns: &session.CompatResponses{}, prompts: session.NewAnthropicPromptCache(nil)}
}

// send forwards one Messages request and returns what the upstream received.
// An empty sessionID sends no session.
func (p *codexProvider) send(sessionID string, texts ...string) sentTurn {
	p.t.Helper()
	parts := []signal{{body: members{"stream": false}}, sessionClient{protocol: messagesProtocol}.history(texts...)}
	if sessionID != "" {
		parts = append(parts, signal{body: members{"metadata": members{"user_id": `{"device_id":"d","account_uuid":"","session_id":"` + sessionID + `"}`}}})
	}
	body := members{}
	for _, part := range parts {
		maps.Copy(body, part.body)
	}
	p.session = session.ExtractSessionInfo(nil, mustJSON(p.t, body), nil)
	p.reply = httptest.NewRecorder()
	_, err := responses.RunConvertedResponses(p.t.Context(), compat.ResponsesInput{
		TextInput: compat.TextInput{Source: messagesProtocol, Body: mustJSON(p.t, body), MappedModel: "gpt-5.4"},
		Profile: compat.ChatProfile{MessagesProfile: gatewayprovider.MessagesProfile{
			ID: 1, Profile: gatewayprovider.Profile{Platform: "openai", Type: "oauth", UsesCodex: true},
		}},
		Model: "claude-sonnet-4-5",
	}, p)
	require.NoError(p.t, err)
	require.Equal(p.t, "ok", gjson.Get(p.reply.Body.String(), "content.0.text").String(), p.reply.Body.String())
	return p.sent[len(p.sent)-1]
}

// userTexts lists the user messages the upstream received.
func (s sentTurn) userTexts() []string {
	var texts []string
	for _, item := range gjson.GetBytes(s.body, "input").Array() {
		if item.Get("role").String() == "user" {
			texts = append(texts, contentText(item.Get("content")))
		}
	}
	return texts
}

// decodeHistory reads a request body the way the gateway decodes client requests.
func decodeHistory(t *testing.T, proto protocol.ProtocolID, body []byte) *ir.Request {
	t.Helper()
	request, err := convert.DecodeRequest(proto, body)
	require.NoError(t, err)
	return request
}

// TestContentAffinity_DigestMatch gives one conversation one digest, however a
// client spells it.
func TestContentAffinity_DigestMatch(t *testing.T) {
	digest := func(t *testing.T, proto protocol.ProtocolID, body []byte) string {
		return session.ContentDigest(decodeHistory(t, proto, body).Messages)
	}
	text := func(proto protocol.ProtocolID, texts ...string) []byte {
		return mustJSON(t, sessionClient{protocol: proto}.history(texts...).body)
	}
	want := digest(t, messagesProtocol, text(messagesProtocol, "Fix it", "Done", "Test it"))
	require.NotEmpty(t, want)
	for _, proto := range textProtocols {
		t.Run("text/"+string(proto), func(t *testing.T) {
			require.Equal(t, want, digest(t, proto, text(proto, "Fix it", "Done", "Test it")))
			require.NotEqual(t, want, digest(t, proto, text(proto, "Fix it", "Done", "Ship it")))
		})
	}
	t.Run("tool loop", func(t *testing.T) {
		require.Equal(t, digest(t, messagesProtocol, parallelLoop(messagesProtocol)), digest(t, messagesProtocol,
			[]byte(strings.ReplaceAll(string(parallelLoop(messagesProtocol)), `{"file_path":"/work/a.txt"}`, `{ "file_path" : "/work/a.txt" }`))))
		require.NotEqual(t, digest(t, messagesProtocol, parallelLoop(messagesProtocol)), digest(t, messagesProtocol,
			[]byte(strings.ReplaceAll(string(parallelLoop(messagesProtocol)), "bravo", "charlie"))))
	})
	t.Run("cache breakpoints and earlier thinking", func(t *testing.T) {
		require.Equal(t, want, digest(t, messagesProtocol, []byte(`{"model":"m","max_tokens":9,"messages":[
			{"role":"user","content":[{"type":"text","text":"Fix it","cache_control":{"type":"ephemeral"}}]},
			{"role":"assistant","content":[{"type":"thinking","thinking":"plan","signature":"sig"},{"type":"text","text":"Done"}]},
			{"role":"user","content":"Test it"}]}`)))
	})
}

// TestContentAffinity_LCPMatching finds the longest known beginning of a
// conversation, within one provider and API key.
func TestContentAffinity_LCPMatching(t *testing.T) {
	chain := func(system string, texts ...string) string {
		body := sessionClient{protocol: messagesProtocol}.history(texts...).body
		body["system"] = system
		request := decodeHistory(t, messagesProtocol, mustJSON(t, body))
		return session.ContentDigestChain(request.System, request.Messages)
	}
	cache := session.NewAnthropicPromptCache(nil)
	short, long := chain("rules", "one"), chain("rules", "one", "two", "three")
	cache.Bind(1, 7, short, "short", "", time.Hour)
	cache.Bind(1, 7, long, "long", "", time.Hour)

	for _, tc := range []struct {
		name          string
		provider, key int64
		chain         string
		want, matched string
	}{
		{"longest prefix", 1, 7, chain("rules", "one", "two", "three", "four", "five"), "long", long},
		{"diverged after the first turn", 1, 7, chain("rules", "one", "other", "three"), "short", short},
		{"other opening", 1, 7, chain("rules", "unrelated"), "", ""},
		{"other instructions", 1, 7, chain("other rules", "one", "two", "three"), "", ""},
		{"other API key", 1, 8, long, "", ""},
		{"other provider", 2, 7, long, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key, matched := cache.Find(tc.provider, tc.key, tc.chain)
			require.Equal(t, tc.want, key)
			require.Equal(t, tc.matched, matched)
		})
	}
	t.Run("prompt cache key follows the conversation", func(t *testing.T) {
		p := newCodexProvider(t)
		cacheIdentity := func(texts ...string) string {
			p.send("", texts...)
			key, _ := p.prompts.Find(1, p.apiKeyID, chainOf(t, texts...))
			return key
		}
		first := cacheIdentity("one")
		require.NotEmpty(t, first)
		require.Equal(t, first, cacheIdentity("one", "two", "three"))
		require.NotEqual(t, first, cacheIdentity("unrelated"))
	})
}

func chainOf(t *testing.T, texts ...string) string {
	t.Helper()
	request := decodeHistory(t, messagesProtocol, mustJSON(t, sessionClient{protocol: messagesProtocol}.history(texts...).body))
	return session.ContentDigestChain(request.System, request.Messages)
}

// responsesContext is the gin context of a Responses request to path.
func responsesContext(path string, headers map[string]string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, path, nil)
	for name, value := range headers {
		c.Request.Header.Set(name, value)
	}
	return c
}

// TestCompaction_SessionContinuity keeps the identity of a conversation whose
// history was replaced by a summary.
func TestCompaction_SessionContinuity(t *testing.T) {
	for _, client := range sessionClients {
		if client.session == "" {
			continue
		}
		t.Run("declared session/"+client.clientType, func(t *testing.T) {
			before := resolveSession(t, client.signal, client.history("Fix the parser", "Done", "Next"))
			after := resolveSession(t, client.signal, client.history("Summary: the parser is fixed.", "Ready", "Continue"))
			for _, purpose := range []session.IdentityPurpose{session.UsageLog, session.Routing, session.StateAccess, session.AffinityHint} {
				want, ok := before.ForPurpose(purpose)
				require.True(t, ok)
				got, _ := after.ForPurpose(purpose)
				require.Equal(t, want, got)
			}
		})
	}
	hash := func(headers map[string]string, body string) string {
		return gatewayhttp.GenerateOpenAISessionHash(responsesContext("/v1/responses", headers), []byte(body))
	}
	const (
		item  = `{"type":"compaction","encrypted_content":"cipher"}`
		first = `{"model":"m","input":[` + item + `,{"role":"user","content":"go on"}]}`
		later = `{"model":"m","input":[` + item + `,{"role":"user","content":"rewritten"},{"role":"assistant","content":"ok"},{"role":"user","content":"more"}]}`
	)
	t.Run("compaction item", func(t *testing.T) {
		require.NotEmpty(t, hash(nil, first))
		require.Equal(t, hash(nil, first), hash(nil, later))
		require.NotEqual(t, hash(nil, first), hash(nil, strings.ReplaceAll(first, "cipher", "other")))
	})
	t.Run("declared session wins over the item", func(t *testing.T) {
		declared := map[string]string{"Session_id": codexSession}
		require.Equal(t, hash(declared, `{"model":"m","input":"Fix the parser"}`), hash(declared, first))
	})
}

// TestCompaction_ProviderStickiness returns to the provider that compacted the
// conversation, since no other account can read its compaction item.
func TestCompaction_ProviderStickiness(t *testing.T) {
	const next = `{"model":"m","input":[{"type":"compaction","encrypted_content":"cipher"},{"role":"user","content":"go on"}]}`
	for name, answer := range map[string]string{
		"buffered": `{"object":"response.compaction","output":[{"type":"compaction","encrypted_content":"cipher"}]}`,
		"streamed": "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"compaction\",\"encrypted_content\":\"cipher\"}}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"output\":[]}}\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			compact := responsesContext("/v1/responses/compact", nil)
			reply := &http.Response{Body: io.NopCloser(strings.NewReader(answer))}
			gatewayhttp.ObserveOpenAICompaction(compact, reply)
			relayed, err := io.ReadAll(reply.Body)
			require.NoError(t, err)
			require.NoError(t, reply.Body.Close())
			require.Equal(t, answer, string(relayed), "observing must not change the reply")

			bound := gatewayhttp.OpenAICompactionSessionHash(compact, []byte(`{"model":"m"}`), false)
			require.NotEmpty(t, bound)
			cache := &sessiontest.StickyCache{}
			require.NoError(t, cache.SetSessionProviderID(t.Context(), 9, bound, 42, time.Hour))

			provider, err := cache.GetSessionProviderID(t.Context(), 9, gatewayhttp.GenerateOpenAISessionHash(responsesContext("/v1/responses", nil), []byte(next)))
			require.NoError(t, err)
			require.EqualValues(t, 42, provider)

			foreign := []byte(strings.ReplaceAll(next, "cipher", "foreign"))
			_, err = cache.GetSessionProviderID(t.Context(), 9, gatewayhttp.GenerateOpenAISessionHash(responsesContext("/v1/responses", nil), foreign))
			require.Error(t, err, "another conversation must not inherit the provider")
		})
	}
	t.Run("ordinary answer binds nothing", func(t *testing.T) {
		c := responsesContext("/v1/responses", nil)
		reply := &http.Response{Body: io.NopCloser(strings.NewReader(`{"output":[{"type":"message"}]}`))}
		gatewayhttp.ObserveOpenAICompaction(c, reply)
		_, err := io.Copy(io.Discard, reply.Body)
		require.NoError(t, err)
		require.NoError(t, reply.Body.Close())
		require.Empty(t, gatewayhttp.OpenAICompactionSessionHash(c, []byte(`{"model":"m"}`), false))
	})
}

// TestContinuation_StaleResponseID covers bug 1: after a compaction or a
// subagent, Claude Code requests continued the turn of a history they no longer
// contain, because all of them share one session ID.
func TestContinuation_StaleResponseID(t *testing.T) {
	const summary = "This session is being continued from a previous conversation. Summary: parser fixed."
	p := newCodexProvider(t)
	for _, step := range []struct {
		name  string
		texts []string
		state string // state the upstream must receive; request N was answered with state-N
	}{
		{"main agent", []string{"Fix the parser"}, ""},
		{"subagent", []string{"Review the parser"}, ""},
		{"main agent continues", []string{"Fix the parser", "Done", "Now the tests"}, "state-0"},
		{"compacted history", []string{summary}, ""},
		{"after compaction", []string{summary, "Ready", "Continue"}, "state-3"},
	} {
		sent := p.send(claudeSession, step.texts...)
		t.Run(step.name, func(t *testing.T) {
			require.Equal(t, step.state, sent.state)
			require.False(t, gjson.GetBytes(sent.body, "previous_response_id").Exists(), "the request replays its whole history")
			var want []string
			for i := 0; i < len(step.texts); i += 2 {
				want = append(want, step.texts[i])
			}
			require.Equal(t, want, sent.userTexts())
		})
	}

	t.Run("rejected anchor is recoverable", func(t *testing.T) {
		reason, recoverable := openai.ClassifyWSErrorEventFromRaw("previous_response_not_found", "invalid_request_error", "Previous response not found")
		require.Equal(t, "previous_response_not_found", reason)
		require.True(t, recoverable)
		payload, removed, err := openai.DropPreviousResponseIDFromRawPayload([]byte(`{"type":"response.create","previous_response_id":"resp_stale","input":[{"role":"user","content":"all of it"}]}`))
		require.NoError(t, err)
		require.True(t, removed)
		require.JSONEq(t, `{"type":"response.create","input":[{"role":"user","content":"all of it"}]}`, string(payload))
	})
}

// TestContinuation_DuplicateOpeningPrompt covers bug 9: two conversations that
// open with the same words were taken for one and shared their turn state.
func TestContinuation_DuplicateOpeningPrompt(t *testing.T) {
	for _, tc := range []struct{ name, first, second string }{
		{"no session", "", ""},
		{"different sessions", claudeSession, codexSession},
		{"session after no session", "", claudeSession},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newCodexProvider(t)
			p.send(tc.first, "hello")
			require.Empty(t, p.send(tc.second, "hello").state)
			require.NotEqual(t, "state-0", p.send(tc.second, "hello", "Hi", "next").state, "state of the first conversation")
		})
	}
	t.Run("other API key", func(t *testing.T) {
		p := newCodexProvider(t)
		p.send(claudeSession, "hello")
		p.apiKeyID = 8
		require.Empty(t, p.send(claudeSession, "hello").state)
	})
	t.Run("same session continues", func(t *testing.T) {
		p := newCodexProvider(t)
		p.send(claudeSession, "hello")
		require.Equal(t, "state-0", p.send(claudeSession, "hello", "Hi", "next").state)
	})
	t.Run("opening text identifies no stored state", func(t *testing.T) {
		info := resolveSession(t, sessionClient{protocol: messagesProtocol}.history("hello"))
		_, ok := info.ForPurpose(session.StateAccess)
		require.False(t, ok)
	})
}
