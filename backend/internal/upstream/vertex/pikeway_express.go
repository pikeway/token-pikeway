package vertex

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// pikeway_express.go builds projectless Gemini Vertex API-key endpoints.

// BuildVertexGeminiExpressURL builds the projectless endpoint for API-key
// authenticated Express mode. Model and action validation matches regional requests.
func BuildVertexGeminiExpressURL(model, action string, stream bool) (string, error) {
	model, action = strings.TrimSpace(model), strings.TrimSpace(action)
	if model == "" {
		return "", errors.New("vertex model is required")
	}
	switch action {
	case "generateContent", "streamGenerateContent", "countTokens":
	default:
		return "", errors.New("unsupported Vertex Gemini action")
	}
	target := fmt.Sprintf("https://aiplatform.googleapis.com/v1/publishers/google/models/%s:%s", url.PathEscape(model), action)
	if stream {
		target += "?alt=sse"
	}
	return target, nil
}
