package protocol

import "strings"

// multipart.go recognizes form parts whose field name depends on the parser.

// AmbiguousMultipartName reports whether the Content-Disposition values of one
// part can name different fields for different parsers: several headers, or an
// RFC 2231 name (name*, name*0). Go prefers the extended name, while an upstream
// that ignores it reads the plain one, for example another model than the one
// billed. The usual filename* and any quoted text are accepted.
func AmbiguousMultipartName(dispositions []string) bool {
	if len(dispositions) != 1 {
		return len(dispositions) > 1
	}
	value := dispositions[0]
	quoted := false
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '\\':
			if quoted {
				i++
			}
		case '"':
			quoted = !quoted
		case ';':
			parameter := pikewayMIMEParameterStart(value[i+1:]) // Pikeway: match MIME whitespace.
			if !quoted && len(parameter) > len("name") && strings.EqualFold(parameter[:len("name*")], "name*") {
				return true
			}
		}
	}
	return false
}
