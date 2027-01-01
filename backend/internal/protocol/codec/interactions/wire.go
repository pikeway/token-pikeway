package interactions

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// wire.go holds the JSON shapes of the Gemini Interactions API and the helpers
// shared by both directions. The gateway serves the stateless text and image
// subset, so the types contain only its fields: strict request decoding turns
// every other field into an error, while upstream replies may carry fields we do
// not know.

const (
	stepUserInput      = "user_input"
	stepSystemInput    = "system_input"
	stepModelOutput    = "model_output"
	stepThought        = "thought"
	stepFunctionCall   = "function_call"
	stepFunctionResult = "function_result"

	statusInProgress     = "in_progress"
	statusCompleted      = "completed"
	statusRequiresAction = "requires_action"
	statusIncomplete     = "incomplete"
	statusContinuation   = "requires_continuation"
	statusFailed         = "failed"
	statusCancelled      = "cancelled"

	contentText   = "text"
	contentImage  = "image"
	mimeSVG       = "image/svg+xml"
	objectType    = "interaction"
	emptyArgument = "{}"
)

// Codec converts Gemini Interactions requests and replies to and from IR.
// Its zero value is ready for use by both sides of an exchange.
type Codec struct{}

// wireText is a text content block.
type wireText struct {
	Type        string         `json:"type"`                 // always "text" in the supported subset
	Text        string         `json:"text"`                 // visible text
	Annotations jsontext.Value `json:"annotations,omitzero"` // citations, returned as received
}

// wireImage is an image content block. The service also accepts a URI, which the
// gateway refuses in requests because it may name a file of another customer.
type wireImage struct {
	Type        string         `json:"type"`                 // always "image"
	Data        string         `json:"data,omitzero"`        // base64 image bytes
	MIMEType    string         `json:"mime_type,omitzero"`   // image encoding
	URI         string         `json:"uri,omitzero"`         // remote location in replies
	Resolution  jsontext.Value `json:"resolution,omitzero"`  // how closely the model looks
	Annotations jsontext.Value `json:"annotations,omitzero"` // role of a reference, such as a mask
}

// wireStep is one conversation step. Each step type uses a few of the fields.
type wireStep struct {
	Type      string           `json:"type"`               // step discriminator
	ID        string           `json:"id,omitzero"`        // function call identifier
	CallID    string           `json:"call_id,omitzero"`   // call answered by a function_result
	Name      string           `json:"name,omitzero"`      // function name
	Arguments jsontext.Value   `json:"arguments,omitzero"` // function arguments object
	Result    jsontext.Value   `json:"result,omitzero"`    // string, content list, or object
	IsError   bool             `json:"is_error,omitzero"`  // whether the function failed
	Signature string           `json:"signature,omitzero"` // continuity token to send back unchanged
	Summary   []jsontext.Value `json:"summary,omitzero"`   // thought summary blocks
	Content   []jsontext.Value `json:"content,omitzero"`   // user, system, or model blocks
}

// wireError is the error object of failed requests, interactions, and streams.
type wireError struct {
	Code    string `json:"code,omitzero"` // machine-readable category
	Message string `json:"message"`       // human-readable explanation
}

// wireInteraction is the interaction resource, buffered or inside stream events.
type wireInteraction struct {
	ID      string           `json:"id,omitzero"`      // identifier; nothing is stored under it
	Object  string           `json:"object,omitzero"`  // always "interaction"
	Status  string           `json:"status"`           // lifecycle state
	Model   string           `json:"model,omitzero"`   // model that served the turn
	Created string           `json:"created,omitzero"` // RFC 3339 creation time
	Updated string           `json:"updated,omitzero"` // RFC 3339 completion time
	Steps   []jsontext.Value `json:"steps,omitzero"`   // generated steps of a buffered reply
	Usage   *wireUsage       `json:"usage,omitzero"`   // token counts of the turn
	Error   *wireError       `json:"error,omitzero"`   // reason of a failed interaction
}

// wireDelta is the increment of a step.delta event.
type wireDelta struct {
	Type      string         `json:"type"`               // increment kind
	Text      string         `json:"text,omitzero"`      // model text
	Content   jsontext.Value `json:"content,omitzero"`   // thought summary block
	Signature string         `json:"signature,omitzero"` // thought signature
	Arguments string         `json:"arguments,omitzero"` // piece of the arguments object
}

// wireEvent is the payload of one stream event.
type wireEvent struct {
	Interaction   *wireInteraction `json:"interaction,omitzero"`    // created and completed events
	InteractionID string           `json:"interaction_id,omitzero"` // status_update events
	Status        string           `json:"status,omitzero"`         // status_update events
	Index         *int             `json:"index,omitzero"`          // step position on step events
	Step          jsontext.Value   `json:"step,omitzero"`           // step.start header
	Delta         jsontext.Value   `json:"delta,omitzero"`          // step.delta increment
	Usage         *wireUsage       `json:"usage,omitzero"`          // running total on step.stop
	Error         *wireError       `json:"error,omitzero"`          // error events
	EventType     string           `json:"event_type"`              // event discriminator
}

// marshal encodes v with a stable member order.
func marshal(v any) ([]byte, error) {
	return json.Marshal(v, json.Deterministic(true), jsontext.AllowInvalidUTF8(true))
}

// unmarshal decodes an upstream document and ignores fields outside the subset.
func unmarshal(raw []byte, dst any) error {
	return json.Unmarshal(raw, dst, jsontext.AllowInvalidUTF8(true))
}

// decodeStrict decodes client JSON at path. A field the gateway does not support
// is an error that names it, because dropping it would change what is asked for.
// Null means that the client left the field out, so any member may be null.
func decodeStrict(path string, raw []byte, dst any) error {
	if jsontext.Value(raw).Kind() == '{' {
		var members map[string]jsontext.Value
		if err := decodeClient(path, raw, &members); err != nil {
			return err
		}
		maps.DeleteFunc(members, func(_ string, value jsontext.Value) bool { return isNull(value) })
		stripped, err := marshal(members)
		if err != nil {
			return err
		}
		raw = stripped
	}
	return decodeClient(path, raw, dst)
}

// decodeClient decodes client JSON at path and names the field of any error.
func decodeClient(path string, raw []byte, dst any) error {
	err := json.Unmarshal(raw, dst, jsontext.AllowInvalidUTF8(true), json.RejectUnknownMembers(true))
	var semantic *json.SemanticError
	if !errors.As(err, &semantic) {
		if err != nil {
			return fmt.Errorf("invalid JSON in %s: %w", pathOrBody(path), err)
		}
		return nil
	}
	for token := range semantic.JSONPointer.Tokens() {
		path = joinPath(path, token)
	}
	if errors.Is(err, json.ErrUnknownName) {
		return unsupported(path)
	}
	return fmt.Errorf("%s has an invalid value", pathOrBody(path))
}

// unsupported reports a documented or unknown field that the gateway refuses.
func unsupported(path string) error {
	return fmt.Errorf("%s is not supported by this gateway", path)
}

func joinPath(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func pathOrBody(path string) string {
	if path == "" {
		return "the request body"
	}
	return path
}

// isNull reports whether raw is absent or an explicit JSON null.
func isNull(raw jsontext.Value) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

// compact returns raw without insignificant whitespace; numbers keep their digits.
func compact(raw jsontext.Value) jsontext.Value {
	out := raw.Clone()
	if err := out.Compact(jsontext.AllowInvalidUTF8(true)); err != nil {
		return raw // Callers pass JSON that already decoded.
	}
	return out
}

// textBlock builds a text content block.
func textBlock(text string) (jsontext.Value, error) {
	return marshal(wireText{Type: contentText, Text: text})
}

// clientModel names the model as the client requested it.
func clientModel(view ir.ClientView, upstream string) string {
	if strings.TrimSpace(view.Model) != "" {
		return view.Model
	}
	return upstream
}
