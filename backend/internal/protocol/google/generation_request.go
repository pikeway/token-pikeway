package google

import (
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

// generation_request.go identifies requests that Google itself bills.
// Google reports no cache-write tokens, so billing has to know which endpoint
// served a request, which model ran, and whether the request refused writes.

const (
	// GeminiAPISurface and VertexSurface publish different cache-write prices.
	GeminiAPISurface GenerationSurface = "gemini_api" // Gemini Developer API
	VertexSurface    GenerationSurface = "vertex"     // Vertex AI
)

// GenerationSurface names a Google API that bills per token. It is empty for
// relays and for the subscription endpoints of Code Assist and Antigravity.
type GenerationSurface string

// GenerationRequest describes one generateContent request as it was sent.
type GenerationRequest struct {
	Surface       GenerationSurface // empty when Google does not bill the request
	Model         string            // model named in the sent request
	CacheWriteOff bool              // the request turned cache writes off
	SentAt        time.Time         // zero when the sender did not record it
}

// GenerationSurfaceForHost returns the API that serves host, with or without a
// port, or an empty surface when Google does not bill requests to it per token.
func GenerationSurfaceForHost(host string) GenerationSurface {
	host, _, _ = strings.Cut(strings.ToLower(host), ":")
	switch {
	case host == "generativelanguage.googleapis.com":
		return GeminiAPISurface
	case host == "aiplatform.googleapis.com",
		strings.HasPrefix(host, "aiplatform.") && strings.HasSuffix(host, ".rep.googleapis.com"),
		strings.HasSuffix(host, "-aiplatform.googleapis.com"):
		return VertexSurface
	}
	return ""
}

// CacheWriteTurnedOff reports whether a generateContent body refuses new cache
// writes. Google accepts both spellings of the field.
func CacheWriteTurnedOff(body []byte) bool {
	mode := gjson.GetBytes(body, "cacheControl.mode")
	if !mode.Exists() {
		mode = gjson.GetBytes(body, "cache_control.mode")
	}
	return mode.String() == "OFF"
}
