package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/TokenFlux/TokenRouter/plugin-sdk/go/sdk"
)

// main.go serves a model-traffic fixture whose behavior is chosen by markers
// inside the inspected content. Host tests can thus request one fault for one
// call from a real process, and every other call of the same process stays
// healthy. Content without a marker is kept unchanged.

// plugin selects behavior from markers and keeps no configuration.
type plugin struct{}

// streamFilter remembers the call and the events already seen by one stream.
type streamFilter struct {
	call sdk.HookCall // client request identity
	seen int          // events delivered to this filter
}

// main serves the fixture through the production SDK entry point.
func main() { sdk.Serve(&plugin{}) }

// Init accepts the host environment.
func (*plugin) Init(context.Context, *sdk.Env) error { return nil }

// HookRequest applies the first marker of a client request.
func (*plugin) HookRequest(ctx context.Context, call sdk.HookCall, body []byte) (sdk.HookVerdict, error) {
	return act(ctx, call, body, 0)
}

// HookResponse applies the first marker of a complete response.
func (*plugin) HookResponse(ctx context.Context, call sdk.HookCall, body []byte) (sdk.HookVerdict, error) {
	return act(ctx, call, body, 0)
}

// HookStream creates state for one stream.
func (*plugin) HookStream(call sdk.HookCall) sdk.StreamFilter { return &streamFilter{call: call} }

// HookEvent applies the first marker of one event.
func (f *streamFilter) HookEvent(ctx context.Context, event sdk.StreamEvent) (sdk.HookVerdict, error) {
	f.seen++
	return act(ctx, f.call, event.Body, f.seen)
}

// act maps each marker to one observable plugin behavior.
func act(ctx context.Context, call sdk.HookCall, body []byte, seen int) (sdk.HookVerdict, error) {
	has := func(marker string) bool { return bytes.Contains(body, []byte("[["+marker+"]]")) }
	switch {
	case has("sleep"):
		<-ctx.Done()
		return sdk.HookVerdict{}, ctx.Err()
	case has("exit"):
		os.Exit(23)
	case has("panic"):
		panic("fixture hook panic")
	case has("error"):
		return sdk.HookVerdict{}, errors.New("fixture hook error")
	case has("huge"):
		return sdk.ReplaceWith([]byte(`{"text":"` + string(bytes.Repeat([]byte("x"), 13<<20)) + `"}`)), nil
	case has("garbage"):
		return sdk.ReplaceWith([]byte("not json")), nil
	case has("reject"):
		return sdk.RejectCall(451, "refused by the fixture"), nil
	case has("drop"):
		return sdk.DropEvent(), nil
	case has("model"):
		return set(body, "model", "another-model")
	case has("type"):
		return set(body, "type", "another.type")
	case has("usage"):
		return set(body, "usage", map[string]int{"input_tokens": 0, "output_tokens": 0, "total_tokens": 0})
	case has("who"):
		identity, err := json.Marshal(map[string]any{"call": call, "seen": seen})
		if err != nil {
			return sdk.HookVerdict{}, err
		}
		quoted, err := json.Marshal(string(identity))
		if err != nil {
			return sdk.HookVerdict{}, err
		}
		return sdk.ReplaceWith(bytes.ReplaceAll(body, []byte("[[who]]"), quoted[1:len(quoted)-1])), nil
	case has("swap"):
		return sdk.ReplaceWith(bytes.ReplaceAll(body, []byte("[[swap]]"), []byte("SWAPPED"))), nil
	}
	return sdk.KeepOriginal(), nil
}

// set replaces one top-level field of a JSON object.
func set(body []byte, field string, value any) (sdk.HookVerdict, error) {
	var object map[string]any
	if err := json.Unmarshal(body, &object); err != nil {
		return sdk.HookVerdict{}, err
	}
	object[field] = value
	changed, err := json.Marshal(object)
	return sdk.ReplaceWith(changed), err
}
