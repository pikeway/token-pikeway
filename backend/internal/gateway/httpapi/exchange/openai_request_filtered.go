package exchange

import (
	"context"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/modelinput"
	gatewayresponses "github.com/TokenFlux/TokenRouter/internal/gateway/provider/responses"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// openai_request_filtered.go binds one native Responses HTTP attempt to the
// request-scoped filtered host policy and fails closed on wrong destinations.

// configureOpenAIRequestFilteredHTTPOptions applies filtered leg policy only when
// the native HTTP caller attached an OpenAIRequestFilteredContext. Legs on untrusted
// or non-pool hosts keep ordinary Responses handling, while an ineligible alternate
// leg is replaced by a Build callback that refuses to send any request.
// @project-doc docs/architecture/gateway_request_lifecycle.md#filtered_responses_failover
func configureOpenAIRequestFilteredHTTPOptions(s *OpenAIResponsesExecutor, c *gin.Context, ctx context.Context, provider *gatewayprovider.ExecutionProvider, input gatewayresponses.HTTPInput, options *gatewayresponses.HTTPOptions) {
	rf, enabled := failover.OpenAIRequestFilteredFromContext(ctx)
	if !enabled || len(rf.Hosts) == 0 || options == nil || s == nil || s.Output == nil {
		return
	}
	limit := s.Output.errorBodyReadLimit()
	options.ReadErrorBodyWithError = func(resp *http.Response) ([]byte, error) {
		if resp == nil || resp.Body == nil {
			return nil, io.ErrUnexpectedEOF
		}
		return io.ReadAll(io.LimitReader(resp.Body, limit))
	}
	host := gatewayprovider.OpenAIRequestFilteredHost(provider, rf.Hosts)
	if rf.Alternate && (host == "" || host == rf.SourceHost) {
		options.Exchange.Build = func(context.Context, []byte) (*http.Request, error) {
			return nil, failover.NewOpenAIRequestFilteredFailure(failover.NextProviderStop)
		}
		return
	}
	if host == "" {
		return
	}

	imageIntent := modelinput.ImageIntent().IsImageGenerationIntent("/v1/responses", input.OriginalModel, input.Body)
	baseBuild := options.Exchange.Build
	options.Exchange.Build = func(reqCtx context.Context, body []byte) (*http.Request, error) {
		req, err := baseBuild(reqCtx, body)
		if err != nil || req == nil {
			return req, err
		}
		wrongDestination := req.URL == nil || req.URL.Scheme != "https" ||
			!strings.EqualFold(strings.TrimSuffix(req.URL.Hostname(), "."), host)
		unsafeReplay := rf.Alternate && !gatewayhttp.OpenAIRequestFilteredReplaySafe(c, body, imageIntent)
		if wrongDestination || unsafeReplay {
			if req.Body != nil {
				_ = req.Body.Close()
			}
			return nil, failover.NewOpenAIRequestFilteredFailure(failover.NextProviderStop)
		}
		return req.WithContext(upstream.WithHTTPUpstreamRedirectsDisabled(req.Context())), nil
	}
	options.RequestFiltered = &gatewayresponses.RequestFilteredOptions{
		Host:              host,
		Alternate:         rf.Alternate,
		ImageIntent:       imageIntent,
		MaxErrorBodyBytes: limit,
		ReplaySafe: func(currentBody []byte) bool {
			return gatewayhttp.OpenAIRequestFilteredReplaySafe(c, currentBody, imageIntent)
		},
		PassthroughRuleMatched: func(payload []byte) bool {
			rules := gatewayhttp.BoundErrorPassthroughService(c)
			return rules != nil && rules.MatchRule(capability.PlatformOpenAI, http.StatusBadRequest, payload) != nil
		},
	}
}
