package gemini

import (
	"strings"

	"github.com/tidwall/gjson"

	geminiwire "github.com/TokenFlux/TokenRouter/internal/protocol/gemini"
)

// image_observation.go counts nonempty inline and file image parts in Gemini
// candidates for image output observations.
// Gemini image billing observes image parts across every candidate in
// one payload. Compatible camelCase and snake_case fields are recognized, and
// an image MIME label plus nonblank data or URI defines the counted image
// observation and excludes empty image-shaped parts.

// CountGeminiImageOutputs counts qualifying image parts across
// all candidates of one valid JSON payload. Empty or invalid JSON returns
// zero; it counts parts per payload, while stream accumulation policy belongs
// to callers.
func CountGeminiImageOutputs(payload []byte) int {
	if len(payload) == 0 || !gjson.ValidBytes(payload) {
		return 0
	}
	count := 0
	gjson.GetBytes(payload, "candidates").ForEach(func(_, candidate gjson.Result) bool {
		candidate.Get("content.parts").ForEach(func(_, part gjson.Result) bool {
			if GeminiPartIsImage(part) {
				count++
			}
			return true
		})
		return true
	})
	return count
}

// GeminiPartIsImage recognizes an inline-data or file-data part with an image
// MIME label and nonblank data or file URI, in camelCase or snake_case. One part
// counts once; the bytes behind it are not decoded or fetched here.
func GeminiPartIsImage(part gjson.Result) bool {
	for _, source := range []struct{ key, data, snake string }{
		{"inlineData", "data", "data"},
		{"inline_data", "data", "data"},
		{"fileData", "fileUri", "file_uri"},
		{"file_data", "fileUri", "file_uri"},
	} {
		media := part.Get(source.key)
		if !media.IsObject() {
			continue
		}
		mimeType := media.Get("mimeType")
		if !mimeType.Exists() {
			mimeType = media.Get("mime_type")
		}
		if !geminiwire.NativeIsGeminiInlineImageMIMEType(strings.ToLower(strings.TrimSpace(mimeType.String()))) {
			continue
		}
		// A MIME label alone carries no observed image.
		data := media.Get(source.data)
		if !data.Exists() {
			data = media.Get(source.snake)
		}
		if strings.TrimSpace(data.String()) != "" {
			return true
		}
	}
	return false
}
