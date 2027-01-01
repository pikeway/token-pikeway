package anthropic

import (
	"bytes"
	"io"
	"net/http"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
)

// pikeway_request_version.go aligns attribution fields with the final outbound UA.
// Header overrides run after defaults and provider fingerprints. Synchronize only
// OAuth requests after those overrides so Messages and counting never capture or
// replay a body containing a different version or third-party entrypoint from its
// actual request header.

func pikewayFinalizeRequestVersion(req *http.Request, body []byte, tokenType string) []byte {
	if req == nil || tokenType != "oauth" {
		return body
	}
	userAgent := GetHeaderRaw(req.Header, "User-Agent")
	if hasClaudeCLIThirdPartyMarker(userAgent) {
		userAgent = sanitizeClaudeOAuthUserAgent(userAgent)
		SetHeaderRaw(req.Header, "User-Agent", userAgent)
	}
	updated := rewriteBillingHeaderBlocks(body, clientmeta.ExtractClaudeCLIVersion(userAgent), true)
	if bytes.Equal(updated, body) {
		return body
	}
	syncPikewayRequestBody(req, updated)
	return updated
}

func syncPikewayRequestBody(req *http.Request, body []byte) {
	if req == nil {
		return
	}
	if req.Body != nil {
		_ = req.Body.Close()
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	req.ContentLength = int64(len(body))
	DeleteHeaderAllForms(req.Header, "Content-Length")
}
