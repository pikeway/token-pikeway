package protocol

import (
	"strings"
	"unicode"
)

// pikeway_multipart.go aligns MIME parameter boundary whitespace with the standard parser.

func pikewayMIMEParameterStart(value string) string {
	return strings.TrimLeftFunc(value, unicode.IsSpace)
}
