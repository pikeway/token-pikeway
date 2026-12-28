package exchange

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// output_openai_chat_completions.go turns converted-stream read failures that
// happen before any client content into provider failover evidence.

// streamReadFailover converts an upstream interruption before client content
// into policy failover evidence. Scanner-line limits, request cancellation and
// excluded body-size errors return original: another provider cannot fix them.
//
// Stream policy applies health and retry handling for upstreamModel and may
// substitute a generic envelope. The classified transport payload is restored
// afterward so final error rules and clients still see the stable code.
func (p *OpenAIResponseOutput) streamReadFailover(
	c *gin.Context,
	provider *gatewayprovider.ExecutionProvider,
	resp *http.Response,
	requestID, upstreamModel string,
	cause, original error,
) error {
	var requestContext context.Context
	if c != nil && c.Request != nil {
		requestContext = c.Request.Context()
	}
	if errors.Is(cause, bufio.ErrTooLong) || !openai.ShouldClassifyUpstreamStreamReadError(cause, httpclient.ErrResponseBodyTooLarge, requestContext) {
		return original
	}
	code, message := openai.ClassifyUpstreamStreamReadError(cause)
	payload, _ := json.Marshal(gin.H{
		"error": gin.H{
			"type":    "upstream_error",
			"code":    code,
			"message": message,
		},
	})
	var responseHeaders http.Header
	if resp != nil {
		responseHeaders = resp.Header
	}
	failoverErr := p.NewStreamPolicyFailureWithModel(
		c, provider, false, requestID, responseHeaders, payload, message, nil, upstreamModel,
	)
	failoverErr.ResponseBody = payload
	return failoverErr
}
