package upstream

import "net/http"

// token_count.go labels token counts the gateway computed itself. Counting
// endpoints answer in the client protocol, which has no field for the origin of
// the number, so the label is a response header. A successful count without it
// came from the upstream counter.

const (
	// TokenCountSourceHeader names where a count came from when it did not come
	// from the upstream.
	TokenCountSourceHeader = "X-Token-Count-Source"
	// TokenCountEstimated marks a count from the local tokenizer.
	TokenCountEstimated = "local-estimate"
	// TokenCountMinimum marks a placeholder: neither the upstream nor the local
	// tokenizer could count the request.
	TokenCountMinimum = "local-minimum"
)

// MarkLocalTokenCount labels a count computed without the upstream. counted
// tells whether the local tokenizer produced it. Call it before the response
// status is written.
func MarkLocalTokenCount(header http.Header, counted bool) {
	source := TokenCountMinimum
	if counted {
		source = TokenCountEstimated
	}
	header.Set(TokenCountSourceHeader, source)
}
