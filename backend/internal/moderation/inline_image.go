package moderation

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"regexp"
	"strings"
)

// inline_image.go removes image bytes that a client pasted into audit text.
//
// Structured image parts are reviewed as images. A serialized conversation can
// also carry the same image as a base64 data URI inside ordinary text, where
// its characters spend the text budget and hide the words behind them from the
// audit service. Only a payload that decodes as a whole to a raster image file
// is removed. Everything else, including the data URI header, stays in review.
//
// Verification covers the format signature and trailer, so a sender could frame
// other bytes as an image. The same sender can submit those words base64-encoded
// without any framing, so this does not widen what an audit can miss.

const (
	// inlineImagePlaceholder replaces a removed payload.
	inlineImagePlaceholder = "[image data omitted]"
	// minInlineImagePayload keeps short payloads in review; they cost little.
	minInlineImagePayload = 256
)

// inlineImageDataURI finds base64 image data URIs, including the JSON-escaped
// form that writes a slash as "\/". Only the header ignores case. Group one is
// the payload, limited to the standard alphabet with trailing padding.
var inlineImageDataURI = regexp.MustCompile(
	`(?i:data:image(?:/|\\/)[a-z0-9][a-z0-9.+-]*(?:;[a-z0-9._+-]+=[a-z0-9._+-]*)*;base64,)[ \t\r\n]*((?:[A-Za-z0-9+/]|\\/)+={0,2})`,
)

// omitInlineImages replaces verified image payloads in audit text with a
// placeholder. Text without such a payload is returned unchanged.
func omitInlineImages(text string) string {
	if !strings.Contains(text, ";base64,") && !strings.Contains(text, ";BASE64,") {
		return text
	}
	var out strings.Builder
	last := 0
	for _, match := range inlineImageDataURI.FindAllStringSubmatchIndex(text, -1) {
		start, end := match[2], match[3]
		if !isInlineImage(text[start:end]) {
			continue
		}
		_, _ = out.WriteString(text[last:start])
		_, _ = out.WriteString(inlineImagePlaceholder)
		last = end
	}
	if last == 0 {
		return text
	}
	_, _ = out.WriteString(text[last:])
	return out.String()
}

// isInlineImage strictly decodes the payload and requires a complete PNG, JPEG,
// GIF, or WebP file. SVG is excluded because its content is readable markup.
func isInlineImage(payload string) bool {
	if len(payload) < minInlineImagePayload {
		return false
	}
	payload = strings.ReplaceAll(payload, `\/`, "/")
	// Reject other content from its first bytes before decoding a large payload.
	head, err := base64.StdEncoding.DecodeString(payload[:16])
	if err != nil || inlineImageFormat(head) == "" {
		return false
	}
	data, err := base64.StdEncoding.Strict().DecodeString(payload)
	if err != nil {
		return false
	}
	switch inlineImageFormat(data) {
	case "png":
		return bytes.HasSuffix(data, []byte("IEND\xaeB`\x82"))
	case "jpeg":
		return bytes.HasSuffix(data, []byte{0xff, 0xd9})
	case "gif":
		return data[len(data)-1] == 0x3b
	default:
		return int(binary.LittleEndian.Uint32(data[4:8])) == len(data)-8
	}
}

// inlineImageFormat names the raster format identified by a file signature.
// Unknown content yields an empty name.
func inlineImageFormat(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		return "jpeg"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "gif"
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "webp"
	default:
		return ""
	}
}
