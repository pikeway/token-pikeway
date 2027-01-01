package traffichook

import (
	"errors"
	"fmt"
	"slices"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// content.go holds the rules for content returned by an extension. Permissions
// and prices depend on the model the client named, so a request keeps its
// model and stream choice. Usage is accounted from the upstream reply before
// any hook runs; the copies shown to the client are restored here so that an
// extension cannot make a client see other numbers than the ones it pays for.

var (
	// errNotObject rejects replacements that are not one JSON object.
	errNotObject = errors.New("replacement is not a JSON object")

	// usagePaths lists every place where a client protocol reports usage.
	usagePaths = []string{"usage", "usageMetadata", "response.usage", "message.usage", "interaction.usage"}

	// terminalEvents end a stream or carry its outcome and can never be dropped.
	terminalEvents = map[string]bool{
		"error": true, "message_start": true, "message_delta": true, "message_stop": true,
		"response.completed": true, "response.done": true, "response.failed": true, "response.incomplete": true,
		"response.cancelled": true, "response.canceled": true,
		"interaction.created": true, "interaction.completed": true,
	}
)

// CheckRequest accepts a changed request that keeps its type, model, and stream choice.
func CheckRequest(original, replacement []byte) ([]byte, error) {
	before, after, err := objects(original, replacement)
	if err != nil {
		return nil, err
	}
	return replacement, sameFields(before, after, "type", "model", "stream")
}

// CheckResponse accepts a changed reply and restores its reported usage.
func CheckResponse(original, replacement []byte) ([]byte, error) {
	if _, _, err := objects(original, replacement); err != nil {
		return nil, err
	}
	return restoreUsage(original, replacement)
}

// CheckEvent accepts a changed or dropped stream event. An event keeps its type
// and usage. Events that end a stream or report usage cannot be dropped.
func CheckEvent(original, replacement []byte) ([]byte, error) {
	if replacement == nil {
		if EndsStream(original) || reportsUsage(original) {
			return nil, errors.New("event that ends the stream or reports usage was dropped")
		}
		return nil, nil
	}
	before, after, err := objects(original, replacement)
	if err != nil {
		return nil, err
	}
	if err := sameFields(before, after, "type", "event_type"); err != nil {
		return nil, err
	}
	return restoreUsage(original, replacement)
}

// EndsStream reports whether an event carries the outcome of its stream.
func EndsStream(event []byte) bool {
	if terminalEvents[eventType(gjson.ParseBytes(event))] {
		return true
	}
	for _, path := range []string{"choices.#.finish_reason", "candidates.#.finishReason"} {
		for _, reason := range gjson.GetBytes(event, path).Array() {
			if reason.Type == gjson.String && reason.Str != "" {
				return true
			}
		}
	}
	return isError(gjson.ParseBytes(event))
}

// isError reports an event that only carries a failure.
func isError(event gjson.Result) bool {
	return eventType(event) == "error" || event.Get("error").IsObject()
}

// eventType reads the event kind; Interactions uses its own field name.
func eventType(event gjson.Result) string {
	if kind := event.Get("type"); kind.Exists() {
		return kind.String()
	}
	return event.Get("event_type").String()
}

// reportsUsage reports whether an event carries usage in any client protocol.
func reportsUsage(event []byte) bool {
	return slices.ContainsFunc(gjson.GetManyBytes(event, usagePaths...), gjson.Result.IsObject)
}

// objects parses both contents and requires the replacement to be one JSON
// object. A repeated field is refused because JSON readers disagree about
// which copy counts.
func objects(original, replacement []byte) (before, after gjson.Result, err error) {
	if !gjson.ValidBytes(replacement) {
		return before, after, errNotObject
	}
	after = gjson.ParseBytes(replacement)
	if !after.IsObject() {
		return before, after, errNotObject
	}
	seen := make(map[string]bool)
	after.ForEach(func(key, _ gjson.Result) bool {
		name := key.String()
		if seen[name] {
			err = fmt.Errorf("replacement repeats %q", name)
		}
		seen[name] = true
		return err == nil
	})
	return gjson.ParseBytes(original), after, err
}

// sameFields requires equal top-level fields.
func sameFields(before, after gjson.Result, fields ...string) error {
	for _, field := range fields {
		if was, is := before.Get(field), after.Get(field); was.Type != is.Type || was.String() != is.String() {
			return fmt.Errorf("replacement changes %q", field)
		}
	}
	return nil
}

// restoreUsage copies every usage report of the original into the replacement
// and removes all others, including repeated fields of the same name.
func restoreUsage(original, replacement []byte) ([]byte, error) {
	var err error
	for i, before := range gjson.GetManyBytes(original, usagePaths...) {
		path := usagePaths[i]
		for gjson.GetBytes(replacement, path).Exists() {
			if replacement, err = sjson.DeleteBytes(replacement, path); err != nil {
				return nil, fmt.Errorf("remove usage: %w", err)
			}
		}
		if before.Exists() {
			if replacement, err = sjson.SetRawBytes(replacement, path, []byte(before.Raw)); err != nil {
				return nil, fmt.Errorf("restore usage: %w", err)
			}
		}
	}
	return replacement, nil
}
