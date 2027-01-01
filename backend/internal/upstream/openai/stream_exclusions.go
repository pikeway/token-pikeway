package openai

import (
	"net/http"
	"slices"
	"strings"
)

// streamExclusions lists the response fields that Codex may ask the upstream to
// omit, by request header. Other fields stay in the stream because the gateway
// reads some of them, such as usage, to bill the request.
var streamExclusions = map[string][]string{
	"x-codex-exclude":               {"tools", "usage.attribution"},
	"x-codex-exclude-stream-fields": {"delta.sequence_number", "reasoning.added.encrypted_content"},
}

// ForwardStreamExclusions copies the permitted stream exclusions of client to
// upstream.
func ForwardStreamExclusions(upstream, client http.Header) {
	for name, permitted := range streamExclusions {
		if fields := streamExclusion(client, name, permitted); fields != "" {
			upstream.Set(name, fields)
		}
	}
}

// StreamExclusionKey returns comparable text for the stream exclusions in
// headers. Connections with different keys produce different events.
func StreamExclusionKey(headers http.Header) string {
	return streamExclusion(headers, "x-codex-exclude", streamExclusions["x-codex-exclude"]) +
		";" + streamExclusion(headers, "x-codex-exclude-stream-fields", streamExclusions["x-codex-exclude-stream-fields"])
}

// streamExclusion joins the permitted fields that header name requests.
func streamExclusion(headers http.Header, name string, permitted []string) string {
	var requested []string
	for field := range strings.SplitSeq(strings.Join(headers.Values(name), ","), ",") {
		requested = append(requested, strings.TrimSpace(field))
	}
	var fields []string
	for _, field := range permitted {
		if slices.Contains(requested, field) {
			fields = append(fields, field)
		}
	}
	return strings.Join(fields, ",")
}
