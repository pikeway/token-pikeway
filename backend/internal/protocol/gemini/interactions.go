package gemini

import (
	"encoding/json"
	"strings"
)

// interactions.go holds the path and the error format of the Interactions API,
// which the entry, authentication, and upstream adapters use without reading an
// interaction. Its errors carry a string code, unlike the Google RPC errors of
// the other /v1beta routes.

// InteractionsEndpoint is the path that creates an interaction.
const InteractionsEndpoint = "/v1beta/interactions"

// interactionsError is the error object of a response, an interaction, or an event.
type interactionsError struct {
	Code    string `json:"code"`    // machine-readable category
	Message string `json:"message"` // human-readable explanation
}

// IsInteractionsEndpoint reports whether path is the Interactions entry or one
// of its resources.
func IsInteractionsEndpoint(path string) bool {
	return path == InteractionsEndpoint || strings.HasPrefix(path, InteractionsEndpoint+"/")
}

// EncodeInteractionsError writes the body of a failed request.
func EncodeInteractionsError(code, message string) []byte {
	// Strings always encode: invalid UTF-8 is replaced.
	body, _ := json.Marshal(struct {
		Error interactionsError `json:"error"`
	}{interactionsError{code, message}})
	return body
}

// EncodeInteractionsErrorEvent writes the payload of the event that ends a failed stream.
func EncodeInteractionsErrorEvent(code, message string) []byte {
	payload, _ := json.Marshal(struct {
		EventType string            `json:"event_type"`
		Error     interactionsError `json:"error"`
	}{"error", interactionsError{code, message}})
	return payload
}

// InteractionsErrorCode returns the documented error code for an HTTP status.
func InteractionsErrorCode(status int) string {
	switch status {
	case 401:
		return "authentication"
	case 402:
		return "payment_required"
	case 403:
		return "permission_denied"
	case 404:
		return "not_found"
	case 429:
		return "rate_limit_exceeded"
	case 501:
		return "unimplemented"
	case 503:
		return "service_unavailable"
	case 504:
		return "deadline_exceeded"
	}
	if status >= 400 && status < 500 {
		return "invalid_request"
	}
	return "api_error"
}

// InteractionsErrorStatus returns the HTTP status that the service documents for
// code. Unknown codes are upstream failures, 502.
func InteractionsErrorStatus(code string) int {
	switch code {
	case "invalid_request", "parameter_unknown":
		return 400
	case "authentication":
		return 401
	case "payment_required":
		return 402
	case "permission_denied":
		return 403
	case "not_found", "model_not_found":
		return 404
	case "rate_limit_exceeded", "quota_exceeded", "too_many_requests":
		return 429
	case "service_unavailable":
		return 503
	case "deadline_exceeded":
		return 504
	default:
		return 502
	}
}
