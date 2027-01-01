package exchange

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	egressadapter "github.com/TokenFlux/TokenRouter/internal/egress/provider"
	gatewayexecution "github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/health"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/transport"
	"github.com/TokenFlux/TokenRouter/internal/ops"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	openaiprotocol "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
	"github.com/TokenFlux/TokenRouter/internal/upstream/ark"
)

// ark_tasks_execution.go exchanges one Ark video task request with the selected
// provider. Creation is a paid write without an idempotency key. A lost reply, a
// server error or a reply without a task ID therefore ends the request, while a
// clear rejection such as 401 or 429 may move to another provider. Error bodies
// that end the request keep Ark's own shape.

// arkTasksEndpoint is the upstream path recorded for every task operation.
const arkTasksEndpoint = "/api/v3/contents/generations/tasks"

// ArkTaskInput describes one task request after admission.
type ArkTaskInput struct {
	Operation ark.Operation
	TaskID    string // Ark identifier for reads and deletions
	Body      []byte // creation request with the group-mapped model
	Model     string // group-mapped creation model
	// ClientModel replaces the provider's model name in a status reply when set.
	ClientModel string
}

// ForwardArkTask sends the request and delivers the reply. A creation returns the
// namespaced task key as ResponseID; a completed status returns billable tokens.
func (s *InferenceExecutor) ForwardArkTask(ctx context.Context, c *gin.Context, target *gatewayprovider.ExecutionProvider, input ArkTaskInput) (*gatewayexecution.Observation, error) {
	started := time.Now()
	if target == nil || !target.View().IsOpenAIApiKey() {
		return nil, errors.New("ark tasks require an OpenAI-compatible API key provider")
	}
	token := strings.TrimSpace(target.View().GetOpenAIProtocolAPIKey())
	baseURL := strings.TrimSpace(target.View().GetCredential("base_url"))
	if token == "" || baseURL == "" {
		return nil, fmt.Errorf("provider %d needs an API key and its own base URL for ark tasks", target.Record.ID)
	}
	base, err := s.Requests.ValidateBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	targetURL, err := ark.TaskURL(base, input.Operation, input.TaskID)
	if err != nil {
		return nil, err
	}
	create := input.Operation == ark.Create
	body, upstreamModel := input.Body, ""
	if create {
		upstreamModel = gatewayprovider.ExecutionModelPolicy(target).Mapped(input.Model)
		if body, err = sjson.SetBytes(body, "model", upstreamModel); err != nil {
			return nil, fmt.Errorf("rewrite ark model: %w", err)
		}
		gatewayhttp.SetOpsUpstreamModel(c, upstreamModel)
	}
	gatewayhttp.SetActualUpstreamEndpoint(c, arkTasksEndpoint)
	upstreamCtx, release := transport.DetachUpstreamContext(ctx)
	defer release()
	proxyURL := ""
	if target.Record.Proxy != nil {
		proxyURL = target.Record.Proxy.URL()
	}
	exchange := &ark.Target{
		ProviderID: target.Record.ID, Operation: input.Operation, URL: targetURL, Token: token,
		UserAgent: target.View().GetOpenAIUserAgent(), StartedAt: started, Enter: s.Enter,
		ApplyHeaders: transport.BindExecutionHeadersWithModel(upstreamCtx, target, upstreamModel),
		Do: func(request *http.Request) (*http.Response, error) {
			return s.Requests.Transport.Do(request, proxyURL, target.Record.ID, target.Record.Concurrency)
		},
		AfterExchange: func(elapsed time.Duration, err error) error {
			// Ops stores whole milliseconds.
			gatewayhttp.SetOpsLatencyMs(c, gatewayhttp.OpsUpstreamLatencyMsKey, elapsed.Milliseconds())
			return s.Requests.Failure.handleResourceExchange(ctx, c, target, err, create)
		},
		BeforeResponse: func(resp *http.Response) error {
			if create {
				if err := ambiguousWriteResponse(c, target, resp.StatusCode); err != nil {
					return err
				}
			}
			if resp.StatusCode >= 300 {
				return s.arkRejection(ctx, c, target, resp, upstreamModel)
			}
			return nil
		},
		ReadBody: func(reader io.Reader) ([]byte, error) {
			if !create {
				return gatewayhttp.ReadUpstreamResponseBody(reader, s.Output.Options.ReadLimit, c, gatewayhttp.OpenAIResponseTooLarge)
			}
			data, err := gatewayhttp.ReadUpstreamResponseBody(reader, s.Output.Options.ReadLimit, c, nil)
			if err != nil || ark.CreatedTaskID(data) == "" {
				gatewayhttp.AppendOpsUpstreamError(c, ops.OpsUpstreamErrorEvent{ProviderID: target.Record.ID, Platform: target.Record.Platform, Kind: "write_outcome_unknown", Reason: string(failover.WriteOutcomeUnknown)})
				return nil, unknownWriteOutcome(target)
			}
			return data, nil
		},
		TransformBody: func(data []byte) []byte {
			if input.ClientModel == "" || gjson.GetBytes(data, "model").Type != gjson.String {
				return data
			}
			if renamed, err := sjson.SetBytes(data, "model", input.ClientModel); err == nil {
				return renamed
			}
			return data
		},
		CopyHeaders: func(out, in http.Header) { egressadapter.WriteFilteredHeaders(out, in, s.Output.Headers) },
	}
	result, err := (ark.Executor{}).Execute(upstreamCtx, upstream.AttemptInput{Protocol: protocol.ProtocolArkVideoTasks, Body: body, Target: exchange}, gatewayhttp.ResponseSink{Writer: c.Writer})
	if err != nil {
		return nil, err
	}
	observed := &gatewayexecution.Observation{
		RequestAttempt: result.RequestAttempt, RequestID: result.RequestID, UpstreamHeaders: result.UpstreamHeaders,
		UpstreamEndpoint: arkTasksEndpoint, Duration: result.Duration, ClientDisconnect: result.ClientDisconnect,
	}
	switch input.Operation {
	case ark.Create:
		observed.ResponseID = ark.TaskKey(ark.CreatedTaskID(result.MediaBody))
		observed.Model, observed.BillingModel, observed.UpstreamModel = input.Model, upstreamModel, upstreamModel
	case ark.Status:
		status := ark.ParseTaskStatus(result.MediaBody)
		observed.ResponseID = ark.TaskKey(input.TaskID)
		observed.UpstreamResponseModel, observed.VideoState = status.Model, status.State
		observed.UsageState = status.UsageState
		observed.Usage = openaiprotocol.ForwardUsage{OutputTokens: status.OutputTokens}
	}
	return observed, nil
}

// arkRejection applies provider health to an error reply. It returns a failover
// error when another provider may help and otherwise delivers Ark's own answer.
func (s *InferenceExecutor) arkRejection(ctx context.Context, c *gin.Context, target *gatewayprovider.ExecutionProvider, resp *http.Response, model string) error {
	body, message := s.Output.ReadReplayableError(resp)
	// A missing task or an invalid request says nothing about the provider.
	decision := provider.UpstreamErrorDecision{}
	var failure *failover.UpstreamFailoverError
	if switchable := resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 429 || resp.StatusCode >= 500; switchable {
		decision = s.Output.ApplyHTTPFailure(ctx, resp, target, body, model)
		failure = (health.OpenAIFailoverPolicy{Health: s.Output.Health}).ResponseFailure(target, resp, body, message, decision)
	}
	if failure != nil && !decision.ShouldReturnGenericError() {
		s.observeRejection(ctx, c, target, resp, body, message, "failover")
		return failure
	}
	s.observeRejection(ctx, c, target, resp, body, message, "http_error")
	gatewayhttp.SetOpsUpstreamError(c, resp.StatusCode, message, "")
	if decision.ShouldReturnGenericError() {
		gatewayhttp.WriteEmbeddingsError(c, http.StatusInternalServerError, "upstream_error", "Upstream gateway error")
	} else if status, kind, text, ok := gatewayhttp.ApplyErrorPassthroughRule(c, target.Record.Platform, resp.StatusCode, body, resp.StatusCode, "upstream_error", "Upstream request failed"); ok {
		gatewayhttp.WriteEmbeddingsError(c, status, kind, text)
	} else {
		gatewayhttp.WriteEmbeddingsUpstreamResponse(c, resp, body, s.Output.Headers)
	}
	return fmt.Errorf("ark returned status %d", resp.StatusCode)
}
