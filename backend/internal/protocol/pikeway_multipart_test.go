package protocol

import "testing"

// pikeway_multipart_test.go checks neutral MIME whitespace and quoted filename boundaries.

func TestPikewayMIMEParameterWhitespace(t *testing.T) {
	for _, whitespace := range []string{" ", "\t", " ", " ", " ", "　"} {
		if got := pikewayMIMEParameterStart(whitespace + "charset=utf-8"); got != "charset=utf-8" {
			t.Errorf("whitespace %q: got %q", whitespace, got)
		}
	}
	for _, disposition := range []string{
		`form-data; name="attachment"; filename="notes; name*=draft.txt"`,
		`form-data; name="attachment"; filename*=UTF-8''notes.txt`,
	} {
		if AmbiguousMultipartName([]string{disposition}) {
			t.Errorf("quoted filename rejected: %s", disposition)
		}
	}
}
