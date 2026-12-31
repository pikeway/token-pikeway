package telemetry

import "strings"

// session_resolution.go defines the administrator diagnostics that explain which
// session a request belonged to and why its provider was chosen.

// maxSessionResolutionBytes bounds each label. Labels name fields and reasons
// the gateway defines, so longer text is not one of them.
const maxSessionResolutionBytes = 96

// SessionResolution describes how the session of a request was found. It never
// holds an identifier or other client data: Source is the name of a field.
type SessionResolution struct {
	Source    string `json:"source,omitempty"`    // header or body field that carried the identifier, or "inferred"
	Declared  bool   `json:"declared"`            // the client named the session itself
	Selection string `json:"selection,omitempty"` // why the provider was chosen, empty when selection did not say
}

// NormalizeSessionResolution returns a bounded copy of in, or nil when it
// explains nothing.
func NormalizeSessionResolution(in *SessionResolution) *SessionResolution {
	if in == nil {
		return nil
	}
	out := SessionResolution{Source: sessionResolutionLabel(in.Source), Selection: sessionResolutionLabel(in.Selection)}
	if out == (SessionResolution{}) {
		return nil
	}
	out.Declared = in.Declared && out.Source != ""
	return &out
}

// Clone returns an independent copy, nil for a nil receiver.
func (r *SessionResolution) Clone() *SessionResolution {
	if r == nil {
		return nil
	}
	return new(*r)
}

func sessionResolutionLabel(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > maxSessionResolutionBytes {
		return ""
	}
	return value
}
