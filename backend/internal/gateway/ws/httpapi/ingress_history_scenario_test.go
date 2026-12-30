package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	gatewayexecution "github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	"github.com/TokenFlux/TokenRouter/internal/gateway/session"
	gatewayws "github.com/TokenFlux/TokenRouter/internal/gateway/ws"
)

// scriptedIngress runs the ingress loop with the real replay codec. It feeds
// client frames and records each request sent upstream.
type scriptedIngress struct {
	gatewayws.IngressPort // unused operations stay nil

	bridge   bool
	storeOff bool
	scope    string // declared execution scope
	frames   []string
	sent     []string // upstream request of each turn
	parents  []string // native parent of each turn
	bound    []string
	lease    *scriptedLease
	leases   int
	respond  func(turn int) *gatewayexecution.Observation
	relayErr func(turn int) error
}

// scriptedLease is a healthy pooled connection.
type scriptedLease struct {
	gatewayws.ConnLease
	id       string
	broken   bool
	noSearch bool // the first request declared no web search
}

// recoveryIngress records whether ingress offers replay recovery for a turn.
type recoveryIngress struct {
	*scriptedIngress
	recoverable *[]bool
}

func (l *scriptedLease) ConnID() string                      { return l.id }
func (l *scriptedLease) IsHealthy() bool                     { return !l.broken }
func (l *scriptedLease) MarkBroken()                         { l.broken = true }
func (l *scriptedLease) Release()                            {}
func (l *scriptedLease) SupportsIdlePingWithoutReader() bool { return false }
func (l *scriptedLease) PingWithTimeout(time.Duration) error { return errors.New("closed") }
func (l *scriptedLease) InitializedWithoutWebSearch() bool   { return l.noSearch }

func (p *scriptedIngress) Parse(raw []byte, _ bool, _ int) (gatewayws.ClientPayload, error) {
	return gatewayws.ClientPayload{
		PayloadRaw: raw, ClientRaw: raw, PayloadBytes: len(raw), OriginalModel: "m",
		PreviousResponseID: gjson.GetBytes(raw, "previous_response_id").String(),
	}, nil
}
func (p *scriptedIngress) ShouldBridge(gatewayws.ClientPayload) bool        { return p.bridge }
func (p *scriptedIngress) GenerateHash([]byte) string                       { return "session" }
func (p *scriptedIngress) ExecutionHash([]byte) string                      { return p.scope }
func (p *scriptedIngress) StoreDisabled([]byte) bool                        { return p.storeOff }
func (p *scriptedIngress) InvalidDigests(int64, string) map[string]struct{} { return nil }
func (p *scriptedIngress) SetRequestState(string, string)                   {}
func (p *scriptedIngress) OpenPool(gatewayws.ClientPayload) error           { return nil }
func (p *scriptedIngress) PinConn(int64, string) bool                       { return true }
func (p *scriptedIngress) UnpinConn(int64, string)                          {}
func (p *scriptedIngress) Header(string) string                             { return "" }
func (p *scriptedIngress) UpdateHeaders(gatewayws.ClientPayload, string)    {}
func (p *scriptedIngress) BindOwner(context.Context, string)                {}
func (p *scriptedIngress) IsDisconnect(err error) bool                      { return err != nil }
func (p *scriptedIngress) IsFailover(err error) bool {
	return strings.Contains(err.Error(), "failover")
}
func (p *scriptedIngress) Log(string)                                         {}
func (p *scriptedIngress) Debug(string)                                       {}
func (p *scriptedIngress) NormalizeLog(v string) string                       { return v }
func (p *scriptedIngress) TruncateLog(v string, _ int) string                 { return v }
func (p *scriptedIngress) SummarizeClose(error) (string, string)              { return "", "" }
func (p *scriptedIngress) BindWarning(_, _ int64, id string, _ error)         { p.bound = append(p.bound, id) }
func (p *scriptedIngress) BridgeIdentity([]byte, string, int) (string, error) { return "", nil }
func (p *scriptedIngress) RecoverAcquire(context.Context) error               { return nil }

func (p *scriptedIngress) ReadClient() ([]byte, error) {
	if len(p.sent) >= len(p.frames) {
		return nil, errors.New("client closed")
	}
	return []byte(p.frames[len(p.sent)]), nil
}

func (p *scriptedIngress) Acquire(int, string, bool, bool, bool) (gatewayws.ConnLease, error) {
	p.leases++
	p.lease = &scriptedLease{id: fmt.Sprintf("conn%d", p.leases)}
	return p.lease, nil
}

func (p *scriptedIngress) run(payload gatewayws.ClientPayload, body []byte) (*gatewayexecution.Observation, error) {
	p.sent, p.parents = append(p.sent, string(body)), append(p.parents, payload.NativeParent)
	turn := len(p.sent)
	if p.relayErr != nil {
		if err := p.relayErr(turn); err != nil {
			return nil, err
		}
	}
	if p.respond != nil {
		return p.respond(turn), nil
	}
	return scriptedResponse(turn), nil
}

func (p *scriptedIngress) Bridge(_ context.Context, payload gatewayws.ClientPayload, body []byte, _ string, _ int) (*gatewayexecution.Observation, error) {
	return p.run(payload, body)
}

func (p *scriptedIngress) Relay(_ int, _ gatewayws.ConnLease, payload gatewayws.ClientPayload) (*gatewayexecution.Observation, error) {
	if len(p.sent) == 0 {
		p.lease.noSearch = !strings.Contains(string(payload.PayloadRaw), "web_search")
	}
	return p.run(payload, payload.PayloadRaw)
}

// scriptedResponse completes turn n as r<n> with one search call and no message.
func scriptedResponse(turn int, extra ...string) *gatewayexecution.Observation {
	call := json.RawMessage(fmt.Sprintf(`{"type":"web_search_call","id":"c%d"}`, turn))
	all := []json.RawMessage{call}
	for _, item := range extra {
		all = append(all, json.RawMessage(item))
	}
	out := &gatewayexecution.Observation{
		RequestID:          fmt.Sprintf("r%d", turn),
		ConversationResult: gatewayexecution.ConversationResult{UpstreamTerminalEvent: "response.completed"},
	}
	out.SetWSReplayInput([]json.RawMessage{call}, true)
	out.SetWSProviderFailoverReplayInput(all)
	return out
}

func (p *scriptedIngress) serve(platform, kind string, store *session.OpenAIWSStateStore, state *gatewayws.IngressState) error {
	loop := gatewayws.IngressSession{State: state, Store: store, Codec: wsReplayCodec{}, Port: p, Options: gatewayws.IngressOptions{
		ProviderID: 7, GroupID: 3, Platform: platform, ProviderType: kind, PreviousRecovery: true,
	}}
	return loop.Run(context.Background(), []byte(p.frames[0]))
}

func requireClientClose(t *testing.T, err error, status int, reason string) {
	t.Helper()
	var closed *gatewayws.ClientCloseError
	require.ErrorAs(t, err, &closed)
	require.Equal(t, status, closed.Status)
	require.Contains(t, closed.Reason, reason)
}

func inputTexts(body string) []string {
	var out []string
	for _, item := range gjson.Get(body, "input").Array() {
		value := item.Get("content").String()
		if value == "" {
			value = item.Get("type").String()
		}
		out = append(out, value)
	}
	return out
}

func userFrame(text, extra string) string {
	return fmt.Sprintf(`{"type":"response.create","input":[{"type":"message","role":"user","content":%q}]%s}`, text, extra)
}

// TestBridgeRejectsUnresolvableParent covers continuation over HTTP. Only the
// last response of this connection can be replayed, and only an API-key
// provider that stored the response can resolve another one itself.
func TestBridgeRejectsUnresolvableParent(t *testing.T) {
	p := &scriptedIngress{bridge: true, frames: []string{userFrame("a", ""), userFrame("b", `,"previous_response_id":"r1"`), userFrame("c", `,"previous_response_id":"r1"`)}}
	err := p.serve("openai", "oauth", nil, &gatewayws.IngressState{})
	requireClientClose(t, err, 1008, "previous_response_id cannot be resolved on this connection")
	require.Len(t, p.sent, 2)
	require.Equal(t, []string{"a", "web_search_call", "b"}, inputTexts(p.sent[1]))

	first := &scriptedIngress{bridge: true, frames: []string{userFrame("a", `,"previous_response_id":"elsewhere"`)}}
	requireClientClose(t, first.serve("openai", "oauth", nil, &gatewayws.IngressState{}), 1008, "cannot be resolved")

	grok := &scriptedIngress{bridge: true, frames: []string{userFrame("a", `,"previous_response_id":"elsewhere"`)}}
	require.NoError(t, grok.serve("grok", "oauth", nil, &gatewayws.IngressState{}))
	require.Len(t, grok.sent, 1)

	store := session.NewOpenAIWSStateStore(nil)
	require.NoError(t, store.BindResponseProvider(context.Background(), 3, "stored", 7, time.Minute))
	native := &scriptedIngress{bridge: true, frames: []string{userFrame("a", `,"previous_response_id":"stored"`), userFrame("b", `,"previous_response_id":"r1"`)}}
	require.NoError(t, native.serve("openai", "apikey", store, &gatewayws.IngressState{}))
	require.Equal(t, []string{"stored", "r1"}, native.parents)
	require.Equal(t, []string{"b"}, inputTexts(native.sent[1]), "the provider holds the earlier conversation")
}

// TestBridgeNewWindowStartsNewHistory sends a stale parent with the first frame
// of a new Codex context window.
func TestBridgeNewWindowStartsNewHistory(t *testing.T) {
	window := func(id, extra string) string {
		return fmt.Sprintf(`,"client_metadata":{"x-codex-turn-metadata":"{\"window_id\":\"%s\"}"}%s`, id, extra)
	}
	frames := []string{userFrame("a", window("t:1", "")), userFrame("b", window("t:2", `,"previous_response_id":"r1"`)), userFrame("c", `,"previous_response_id":"r2"`)}
	for _, bridge := range []bool{true, false} {
		p := &scriptedIngress{bridge: bridge, storeOff: true, frames: frames}
		require.NoError(t, p.serve("openai", "oauth", nil, &gatewayws.IngressState{}))
		require.Len(t, p.sent, 3)
		require.Equal(t, []string{"b"}, inputTexts(p.sent[1]))
		require.NotContains(t, p.sent[1], "previous_response_id")
	}
	unchanged := &scriptedIngress{bridge: true, frames: []string{userFrame("a", ""), userFrame("b", window("t:1", `,"previous_response_id":"r1"`))}}
	require.NoError(t, unchanged.serve("openai", "oauth", nil, &gatewayws.IngressState{WindowID: "t:1"}))
	require.Equal(t, []string{"a", "web_search_call", "b"}, inputTexts(unchanged.sent[1]))
}

// TestBridgeHistoryAfterCompaction resumes from the compacted window. The
// trigger commands one turn and never stays in the history.
func TestBridgeHistoryAfterCompaction(t *testing.T) {
	trigger := `{"type":"response.create","previous_response_id":"r1","input":[{"type":"compaction_trigger"}]}`
	for name, tc := range map[string]struct {
		output []string
		want   []string
	}{
		"compacted": {[]string{`{"type":"compaction","encrypted_content":"x"}`}, []string{"compaction", "b"}},
		"refused":   {nil, []string{"a", "web_search_call", "web_search_call", "b"}},
	} {
		t.Run(name, func(t *testing.T) {
			p := &scriptedIngress{bridge: true, frames: []string{userFrame("a", ""), trigger, userFrame("b", `,"previous_response_id":"r2"`)}}
			p.respond = func(turn int) *gatewayexecution.Observation {
				if turn == 2 {
					return scriptedResponse(turn, tc.output...)
				}
				return scriptedResponse(turn)
			}
			require.NoError(t, p.serve("openai", "oauth", nil, &gatewayws.IngressState{}))
			require.Equal(t, []string{"a", "web_search_call", "compaction_trigger"}, inputTexts(p.sent[1]))
			require.Equal(t, tc.want, inputTexts(p.sent[2]))
		})
	}
}

// TestBridgeHistoryLimit sends a request too large to retain. It is served and
// can still fail over, while a turn that needs the lost history asks the client
// to reconnect without blaming the provider.
func TestBridgeHistoryLimit(t *testing.T) {
	large := userFrame(strings.Repeat("x", 65<<20), "")
	p := &scriptedIngress{bridge: true, frames: []string{large, userFrame("b", `,"previous_response_id":"r1"`)}}
	err := p.serve("openai", "oauth", nil, &gatewayws.IngressState{})
	requireClientClose(t, err, 1013, "bridge replay history unavailable")
	require.ErrorIs(t, err, gatewayws.ErrBridgeHistoryUnavailable)
	require.False(t, gatewayws.EntryShouldReportFailure(err))
	require.Len(t, p.sent, 1)

	retry := &scriptedIngress{bridge: true, frames: []string{userFrame("a", ""), large}}
	retry.relayErr = func(turn int) error {
		if turn == 2 {
			return errors.New("failover")
		}
		return nil
	}
	payload, current := gatewayws.CurrentTurnRetryPayload(retry.serve("openai", "oauth", nil, &gatewayws.IngressState{}))
	require.True(t, current)
	require.Greater(t, len(payload), 65<<20)
}

// TestBridgeKeepsTurnStatePrivate leaves the shared state of native sockets
// untouched by a bridged connection.
func TestBridgeKeepsTurnStatePrivate(t *testing.T) {
	store := session.NewOpenAIWSStateStore(nil)
	store.BindSessionTurnState(3, "session", "native", time.Minute)
	state := &gatewayws.IngressState{}
	p := &scriptedIngress{bridge: true, frames: []string{userFrame("a", "")}, respond: func(turn int) *gatewayexecution.Observation {
		out := scriptedResponse(turn)
		out.ResponseHeaders = map[string][]string{"X-Codex-Turn-State": {"bridge"}}
		return out
	}}
	require.NoError(t, p.serve("openai", "oauth", store, state))
	require.Equal(t, "bridge", state.TurnState)
	stored, _ := store.GetSessionTurnState(3, "session")
	require.Equal(t, "native", stored)

	// A native socket uses the state of its own thread, not of its session.
	thread := &gatewayws.IngressState{}
	native := &scriptedIngress{scope: "thread", frames: []string{userFrame("a", "")}}
	require.NoError(t, native.serve("openai", "oauth", store, thread))
	require.Empty(t, thread.TurnState)
}

// TestUndeclaredSessionReadsNoSharedState stores turn state under a thread and
// under the hash that clients with the same first message share. Only a client
// that declares the thread continues from stored state.
func TestUndeclaredSessionReadsNoSharedState(t *testing.T) {
	store := session.NewOpenAIWSStateStore(nil)
	store.BindSessionTurnState(3, "session", "another conversation", time.Minute)
	store.BindSessionTurnState(3, "thread", "own thread", time.Minute)
	for _, tc := range []struct{ scope, want string }{{"", ""}, {"thread", "own thread"}} {
		state := &gatewayws.IngressState{}
		p := &scriptedIngress{scope: tc.scope, frames: []string{userFrame("hello", "")}}
		require.NoError(t, p.serve("openai", "oauth", store, state))
		require.Equal(t, tc.want, state.TurnState, "scope %q", tc.scope)
		require.Equal(t, "session", state.SessionHash, "affinity still uses the opening")
	}
}

// TestPooledRecoveryNeedsCompleteReplay retries a missing previous response
// only while the connection has seen the whole conversation.
func TestPooledRecoveryNeedsCompleteReplay(t *testing.T) {
	search := `,"tools":[{"type":"web_search"}]`
	frames := []string{userFrame("a", search), userFrame("b", search+`,"previous_response_id":"r1"`)}
	for name, message := range map[string][]string{"complete": nil, "message not retained": {`{"type":"message","role":"assistant"}`}} {
		t.Run(name, func(t *testing.T) {
			var recoverable []bool
			p := &recoveryIngress{scriptedIngress: &scriptedIngress{frames: frames}, recoverable: &recoverable}
			p.respond = func(turn int) *gatewayexecution.Observation {
				out := scriptedResponse(turn, message...)
				if message == nil {
					out.SetWSReplayInput(nil, false)
					out.SetWSProviderFailoverReplayInput(nil)
				}
				return out
			}
			loop := gatewayws.IngressSession{State: &gatewayws.IngressState{}, Codec: wsReplayCodec{}, Port: p, Options: gatewayws.IngressOptions{Platform: "openai", PreviousRecovery: true}}
			require.NoError(t, loop.Run(context.Background(), []byte(frames[0])))
			require.Equal(t, []bool{true, message == nil}, recoverable)
		})
	}
}

func (p *recoveryIngress) Relay(turn int, lease gatewayws.ConnLease, payload gatewayws.ClientPayload) (*gatewayexecution.Observation, error) {
	*p.recoverable = append(*p.recoverable, payload.PreviousRecoverable)
	return p.scriptedIngress.Relay(turn, lease, payload)
}

// TestPooledWebSearchActivation adds web search on a later turn. The Codex
// endpoint refuses it on a socket opened without search, so the turn moves to a
// new one with the complete conversation.
func TestPooledWebSearchActivation(t *testing.T) {
	search := `,"tools":[{"type":"web_search"}],"previous_response_id":"r1"`
	p := &scriptedIngress{storeOff: true, frames: []string{userFrame("a", ""), userFrame("b", search)}, respond: messageResponse}
	require.NoError(t, p.serve("openai", "oauth", nil, &gatewayws.IngressState{}))
	require.Equal(t, 2, p.leases)
	require.Equal(t, []string{"a", "answer", "b"}, inputTexts(p.sent[1]))
	require.NotContains(t, p.sent[1], "previous_response_id")

	unknown := &scriptedIngress{storeOff: true, frames: []string{userFrame("a", `,"previous_response_id":"elsewhere"`), userFrame("b", search)}}
	requireClientClose(t, unknown.serve("openai", "oauth", nil, &gatewayws.IngressState{}), 1008, "web search activation requires complete input history")
}

// messageResponse completes a turn with only an assistant message.
func messageResponse(turn int) *gatewayexecution.Observation {
	out := &gatewayexecution.Observation{
		RequestID:          fmt.Sprintf("r%d", turn),
		ConversationResult: gatewayexecution.ConversationResult{UpstreamTerminalEvent: "response.completed"},
	}
	out.SetWSProviderFailoverReplayInput([]json.RawMessage{json.RawMessage(`{"type":"message","role":"assistant","content":"answer"}`)})
	return out
}
