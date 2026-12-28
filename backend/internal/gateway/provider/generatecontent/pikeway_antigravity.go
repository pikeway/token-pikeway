package generatecontent

import (
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
	"github.com/TokenFlux/TokenRouter/internal/upstream/antigravity"
)

// pikeway_antigravity.go is a Pikeway addition: requests of the official
// Antigravity client go upstream as the client wrote them. The fixes for other
// clients (an identity prompt, rewritten tool schemas) only distort them.

// pikewayPatch applies patch unless the official client sent body.
func (a *geminiExecutionAdapter) pikewayPatch(body []byte, patch func([]byte) ([]byte, error)) ([]byte, error) {
	if clientmeta.AntigravityClientMismatch(a.c.GetHeader("User-Agent"), body) == "" {
		return body, nil
	}
	return patch(body)
}

// pikewayWrap keeps the client's own request id when it sent one.
func pikewayWrap(project, model string, body []byte) ([]byte, error) {
	wrapped, err := antigravity.WrapV1InternalRequest(project, model, body)
	if err != nil {
		return nil, err
	}
	if id := gjson.GetBytes(body, "labels.request_id").String(); id != "" {
		return sjson.SetBytes(wrapped, "requestId", id)
	}
	return wrapped, nil
}
