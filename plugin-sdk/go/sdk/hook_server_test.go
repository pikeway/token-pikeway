package sdk

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pluginpb "github.com/TokenFlux/TokenRouter/plugin-sdk/go/pluginpb/v1"
)

// hookPlugin counts the events of each stream and labels replacements with the count.
type hookPlugin struct {
	created int      // stream filters created by the SDK
	call    HookCall // most recent call identity
}

// countingFilter owns the event count of one stream.
type countingFilter struct {
	seen int // delivered events
}

// Init accepts the fixture environment.
func (*hookPlugin) Init(context.Context, *Env) error { return nil }

// HookRequest returns the verdict named by the request body.
func (p *hookPlugin) HookRequest(_ context.Context, call HookCall, body []byte) (HookVerdict, error) {
	p.call = call
	switch string(body) {
	case "reject":
		return RejectCall(429, "slow down"), nil
	case "bad-status":
		return RejectCall(200, "no"), nil
	case "error":
		return HookVerdict{}, errors.New("broken")
	}
	return KeepOriginal(), nil
}

// HookStream creates one counting filter.
func (p *hookPlugin) HookStream(HookCall) StreamFilter {
	p.created++
	return &countingFilter{}
}

// HookEvent replaces each event with its position in this filter.
func (f *countingFilter) HookEvent(context.Context, StreamEvent) (HookVerdict, error) {
	f.seen++
	return ReplaceWith(fmt.Appendf(nil, `{"seen":%d}`, f.seen)), nil
}

// newHookServer returns an initialized adapter around the fixture.
func newHookServer(p Plugin) *server {
	s := newServer(p, nil, slog.New(slog.DiscardHandler))
	s.env = &Env{}
	return s
}

// TestHookVerdictsCrossTheTransport converts each verdict and the call identity.
func TestHookVerdictsCrossTheTransport(t *testing.T) {
	p := &hookPlugin{}
	s := newHookServer(p)
	ask := func(body string) (*pluginpb.HookVerdict, error) {
		return s.HookRequest(t.Context(), &pluginpb.HookRequestRequest{
			Call: &pluginpb.HookCall{Id: "c1", Protocol: "openai_responses", Operation: "generate", Model: "m", Stream: true, GroupId: 3, Caller: "h"},
			Body: []byte(body),
		})
	}
	kept, err := ask("{}")
	if err != nil || len(kept.Body) != 0 || kept.Drop || kept.Reject != nil {
		t.Fatalf("keep: %v %v", kept, err)
	}
	if p.call != (HookCall{ID: "c1", Protocol: "openai_responses", Operation: "generate", Model: "m", Stream: true, GroupID: 3, Caller: "h"}) {
		t.Fatalf("call: %+v", p.call)
	}
	rejected, err := ask("reject")
	if err != nil || rejected.Reject.GetStatus() != 429 || rejected.Reject.GetMessage() != "slow down" {
		t.Fatalf("reject: %v %v", rejected, err)
	}
	if bounded, _ := ask("bad-status"); bounded.Reject.GetStatus() != 403 {
		t.Fatalf("status outside the client range: %v", bounded)
	}
	if _, err := ask("error"); status.Code(err) != codes.Internal {
		t.Fatalf("author error: %v", err)
	}
	if _, err := s.HookResponse(t.Context(), &pluginpb.HookResponseRequest{}); status.Code(err) != codes.Unimplemented {
		t.Fatalf("missing hook: %v", err)
	}
}

// TestStreamFiltersFollowTheCallIdentity keeps interleaved streams apart and
// releases their state at the reported end, after idling, and at the size limit.
func TestStreamFiltersFollowTheCallIdentity(t *testing.T) {
	p := &hookPlugin{}
	s := newHookServer(p)
	send := func(id string) string {
		verdict, err := s.HookStreamEvent(t.Context(), &pluginpb.HookStreamEventRequest{Call: &pluginpb.HookCall{Id: id}})
		if err != nil {
			t.Fatal(err)
		}
		return string(verdict.Body)
	}
	if send("a") != `{"seen":1}` || send("b") != `{"seen":1}` || send("a") != `{"seen":2}` || p.created != 2 {
		t.Fatal("interleaved streams share state")
	}
	if _, err := s.HookStreamEnd(t.Context(), &pluginpb.HookStreamEndRequest{CallId: "a"}); err != nil {
		t.Fatal(err)
	}
	if send("a") != `{"seen":1}` {
		t.Fatal("ended stream kept its state")
	}
	s.filters.open["b"].used = time.Now().Add(-2 * hookFilterIdle)
	for i := range hookFilterLimit - 1 {
		send(fmt.Sprint(i))
	}
	if _, kept := s.filters.open["b"]; kept || len(s.filters.open) > hookFilterLimit {
		t.Fatalf("expired stream retained among %d", len(s.filters.open))
	}
	for i := range 10 {
		send(fmt.Sprint("more", i))
	}
	if len(s.filters.open) > hookFilterLimit {
		t.Fatalf("filters: %d", len(s.filters.open))
	}
}

// TestHookServiceNeedsAnImplementedHook leaves older plugins without the service.
func TestHookServiceNeedsAnImplementedHook(t *testing.T) {
	if implementsHook(&handlerPlugin{}) || !implementsHook(&hookPlugin{}) {
		t.Fatal("hook registration does not follow the implementation")
	}
}
