package protocol

import (
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

// google_request.go identifies requests that Google itself bills.
// Google reports no cache-write tokens, so billing has to know which endpoint
// served a request, which model ran, and whether the request refused writes.

const (
	// GoogleGeminiAPI and GoogleVertex publish different cache-write prices.
	GoogleGeminiAPI GoogleSurface = "gemini_api" // Gemini Developer API
	GoogleVertex    GoogleSurface = "vertex"     // Vertex AI
)

// GoogleSurface names a Google API that bills per token. It is empty for
// relays and for the subscription endpoints of Code Assist and Antigravity.
type GoogleSurface string

// GoogleRequest describes one generateContent request as it was sent.
type GoogleRequest struct {
	Surface       GoogleSurface // empty when Google does not bill the request
	Model         string        // model named in the sent request
	CacheWriteOff bool          // the request turned cache writes off
	SentAt        time.Time     // zero when the sender did not record it
}

// GoogleSurfaceForHost returns the API that serves host, with or without a
// port, or an empty surface when Google does not bill requests to it per token.
func GoogleSurfaceForHost(host string) GoogleSurface {
	host, _, _ = strings.Cut(strings.ToLower(host), ":")
	switch {
	case host == "generativelanguage.googleapis.com":
		return GoogleGeminiAPI
	case host == "aiplatform.googleapis.com",
		strings.HasPrefix(host, "aiplatform.") && strings.HasSuffix(host, ".rep.googleapis.com"),
		strings.HasSuffix(host, "-aiplatform.googleapis.com"):
		return GoogleVertex
	}
	return ""
}

// GoogleCacheWriteOff reports whether a generateContent body refuses new cache
// writes. Google accepts both spellings of the field.
func GoogleCacheWriteOff(body []byte) bool {
	mode := gjson.GetBytes(body, "cacheControl.mode")
	if !mode.Exists() {
		mode = gjson.GetBytes(body, "cache_control.mode")
	}
	return mode.String() == "OFF"
}
