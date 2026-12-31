package protocol

import (
	"regexp"
	"strings"
)

// context_limit.go recognizes a prompt that is too long for its model and gives
// the failure the form that each client protocol expects. Claude Code compacts
// after a message that starts with "prompt is too long"; Codex and other OpenAI
// clients look for the code context_length_exceeded.

const (
	// ContextOverflowCode is the OpenAI error code for a prompt that does not fit.
	ContextOverflowCode = "context_length_exceeded"

	contextOverflowPrefix = "prompt is too long"
)

// googleInputOverflow matches Google's refusal, which may state the token count
// in parentheses.
var googleInputOverflow = regexp.MustCompile(`input token count\s*(?:\([^)]*\)\s*)?exceeds the maximum`)

// IsContextOverflowMessage reports whether an error message or code says that
// the prompt does not fit the context window. Output token limits do not count.
func IsContextOverflowMessage(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	for _, phrase := range []string{contextOverflowPrefix, "context_too_large", ContextOverflowCode, "maximum context length", "max context length"} {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	if googleInputOverflow.MatchString(lower) {
		return true
	}
	if !strings.Contains(lower, "exceed") && !strings.Contains(lower, "too large") && !strings.Contains(lower, "too long") {
		return false
	}
	return strings.Contains(lower, "context window") || strings.Contains(lower, "context length") ||
		strings.Contains(lower, "token limit") && strings.Contains(lower, "context")
}

// ContextOverflowMessage returns message in the form that Messages clients
// recognize. Other failures keep their text. Status zero means unknown.
func ContextOverflowMessage(status int, message string) string {
	if !isContextOverflow(status, message) || strings.HasPrefix(strings.ToLower(strings.TrimSpace(message)), contextOverflowPrefix) {
		return message
	}
	return contextOverflowPrefix + ": " + message
}

// ContextOverflowErrorCode returns the code for OpenAI clients. It replaces only
// a missing code or one that repeats the error category. Status zero means
// unknown.
func ContextOverflowErrorCode(status int, kind, code, message string) string {
	switch code {
	case "", kind, "invalid_request_error", "invalid_request", "INVALID_ARGUMENT":
		if isContextOverflow(status, message) {
			return ContextOverflowCode
		}
	}
	return code
}

// isContextOverflow excludes failures whose status names another cause.
func isContextOverflow(status int, message string) bool {
	switch status {
	case 0, 400, 413, 422:
		return IsContextOverflowMessage(message)
	}
	return false
}
