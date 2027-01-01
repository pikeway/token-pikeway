package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/TokenFlux/TokenRouter/plugin-sdk/go/sdk"
)

// main.go is a complete model-traffic plugin. It refuses requests that contain
// a blocked phrase and masks phrases in complete and streamed replies.
//
// The guard reads only string values of JSON, so the same code serves every
// client protocol. Streamed text arrives in fragments of a few characters. The
// stream filter therefore masks a phrase only when one event contains all of
// it; a stricter plugin would hold back text between events, or reject streams.

// visibleText names the JSON fields whose strings hold conversation text. Other
// strings, such as identifiers and event types, stay untouched.
var visibleText = map[string]bool{
	"text": true, "content": true, "delta": true, "input": true, "instructions": true,
	"output_text": true, "parts": true, "prompt": true, "system": true, "thinking": true,
}

// guard holds the live configuration of this process.
type guard struct {
	env *sdk.Env // configuration and logging
}

// main runs the plugin until the host stops it.
func main() { sdk.Serve(&guard{}) }

// Init keeps the environment; configuration is read for each call.
func (g *guard) Init(_ context.Context, env *sdk.Env) error {
	g.env = env
	return nil
}

// ConfigChanged accepts new phrases without a restart.
func (g *guard) ConfigChanged(context.Context, sdk.Config) error { return nil }

// HookRequest refuses a request that contains a blocked phrase.
func (g *guard) HookRequest(_ context.Context, call sdk.HookCall, body []byte) (sdk.HookVerdict, error) {
	document, err := decode(body)
	if err != nil {
		return sdk.HookVerdict{}, err
	}
	found := false
	rewrite(document, false, func(text string) string {
		for _, phrase := range g.phrases("blocked") {
			found = found || strings.Contains(text, phrase)
		}
		return text
	})
	if found {
		g.env.Logger.Info("Request refused", "protocol", call.Protocol, "group_id", call.GroupID)
		return sdk.RejectCall(403, "The request contains a phrase that is not allowed here."), nil
	}
	return sdk.KeepOriginal(), nil
}

// HookResponse masks phrases in a complete reply.
func (g *guard) HookResponse(_ context.Context, _ sdk.HookCall, body []byte) (sdk.HookVerdict, error) {
	return g.mask(body)
}

// HookStream needs no state because every event is masked on its own.
func (g *guard) HookStream(sdk.HookCall) sdk.StreamFilter { return g }

// HookEvent masks phrases in one streamed event.
func (g *guard) HookEvent(_ context.Context, event sdk.StreamEvent) (sdk.HookVerdict, error) {
	return g.mask(event.Body)
}

// mask replaces each phrase with asterisks and keeps untouched bodies as they are.
func (g *guard) mask(body []byte) (sdk.HookVerdict, error) {
	phrases := g.phrases("masked")
	if len(phrases) == 0 {
		return sdk.KeepOriginal(), nil
	}
	document, err := decode(body)
	if err != nil {
		return sdk.HookVerdict{}, err
	}
	changed := false
	document = rewrite(document, false, func(text string) string {
		for _, phrase := range phrases {
			if strings.Contains(text, phrase) {
				text, changed = strings.ReplaceAll(text, phrase, strings.Repeat("*", utf8.RuneCountInString(phrase))), true
			}
		}
		return text
	})
	if !changed {
		return sdk.KeepOriginal(), nil
	}
	result, err := json.Marshal(document)
	return sdk.ReplaceWith(result), err
}

// phrases returns the nonempty lines of one configuration field.
func (g *guard) phrases(field string) []string {
	var result []string
	for line := range strings.SplitSeq(g.env.Config.String(field), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			result = append(result, line)
		}
	}
	return result
}

// decode keeps JSON numbers in their original notation.
func decode(body []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var document any
	err := decoder.Decode(&document)
	return document, err
}

// rewrite applies change to conversation text at any depth and returns the value.
func rewrite(value any, visible bool, change func(string) string) any {
	switch item := value.(type) {
	case string:
		if visible {
			return change(item)
		}
	case []any:
		for i := range item {
			item[i] = rewrite(item[i], visible, change)
		}
	case map[string]any:
		for key := range item {
			item[key] = rewrite(item[key], visibleText[key], change)
		}
	}
	return value
}
