package anthropic

import (
	"bytes"
	"io"
	"net/http"
)

// pikeway_request_version.go aligns existing attribution fields with the final outbound UA.
// Header overrides run after defaults and provider fingerprints. Synchronize only
// OAuth requests after those overrides so Messages and counting never capture or
// replay a body containing a different version from its actual request header.

func pikewayFinalizeRequestVersion(req *http.Request, body []byte, tokenType string) []byte {
	if req == nil || tokenType != "oauth" {
		return body
	}
	updated := SyncBillingHeaderVersion(body, GetHeaderRaw(req.Header, "User-Agent"))
	if bytes.Equal(updated, body) {
		return body
	}
	_ = req.Body.Close()
	req.Body = io.NopCloser(bytes.NewReader(updated))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(updated)), nil }
	req.ContentLength = int64(len(updated))
	DeleteHeaderAllForms(req.Header, "Content-Length")
	return updated
}
