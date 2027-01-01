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

const mimeSVG = "image/svg+xml"

// CountGeminiImageOutputs counts qualifying image parts across
// all candidates of one valid JSON payload. Empty or invalid JSON returns
// zero; it counts parts per payload, while stream accumulation policy belongs
// to callers.
//
// Draft images inside thoughts are free. A candidate that returns a drawing
// together with its flattened bitmap preview delivers one image, so drawings and
// bitmaps are counted apart and the larger number applies.
func CountGeminiImageOutputs(payload []byte) int {
	if len(payload) == 0 || !gjson.ValidBytes(payload) {
		return 0
	}
	count := 0
	gjson.GetBytes(payload, "candidates").ForEach(func(_, candidate gjson.Result) bool {
		raster, svg := 0, 0
		candidate.Get("content.parts").ForEach(func(_, part gjson.Result) bool {
			switch mimeType := imageMIME(part); {
			case mimeType == "" || part.Get("thought").Bool():
			case mimeType == mimeSVG:
				svg++
			default:
				raster++
			}
			return true
		})
		count += max(raster, svg)
		return true
	})
	return count
}

// imageMIME returns the image MIME label of an inline-data or file-data part with
// nonblank data or file URI, in camelCase or snake_case, or an empty string. The
// bytes behind the part are not decoded or fetched here.
func imageMIME(part gjson.Result) string {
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
		label := media.Get("mimeType")
		if !label.Exists() {
			label = media.Get("mime_type")
		}
		mimeType := strings.ToLower(strings.TrimSpace(label.String()))
		if mimeType != mimeSVG && !geminiwire.NativeIsGeminiInlineImageMIMEType(mimeType) {
			continue
		}
		// A MIME label alone carries no observed image.
		data := media.Get(source.data)
		if !data.Exists() {
			data = media.Get(source.snake)
		}
		if strings.TrimSpace(data.String()) != "" {
			return mimeType
		}
	}
	return ""
}
