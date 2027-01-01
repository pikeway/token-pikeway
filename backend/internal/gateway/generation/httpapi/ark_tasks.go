package httpapi

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	keyhttp "github.com/TokenFlux/TokenRouter/internal/apikey/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayexchange "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi/exchange"
	gatewayvideo "github.com/TokenFlux/TokenRouter/internal/gateway/video"
	"github.com/TokenFlux/TokenRouter/internal/identity/httpapi/authctx"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/upstream/ark"
)

// ark_tasks.go admits Ark video tasks and serves their status and deletion.
// A task belongs to the user, key, group and provider that created it. Reads and
// deletions go to that provider only and never select another one. The first
// status read that reports success charges the tokens Ark counted.
// @project-doc docs/interfaces/openai_upstream.md#ark_video_tasks

// arkRequest holds the authenticated state shared by the three task operations.
type arkRequest struct {
	h       *Handler
	c       *gin.Context
	key     *apikey.APIKey
	subject authctx.AuthSubject
	log     *zap.Logger
	started bool // shared output flag for slot waits
}

// ArkTaskCreate submits a new Ark video task.
func (h *Handler) ArkTaskCreate(c *gin.Context) { h.arkTask(c, ark.Create) }

// ArkTaskStatus reads a task created by the same user and key.
func (h *Handler) ArkTaskStatus(c *gin.Context) { h.arkTask(c, ark.Status) }

// ArkTaskDelete cancels or removes a task created by the same user and key.
func (h *Handler) ArkTaskDelete(c *gin.Context) { h.arkTask(c, ark.Delete) }

func (h *Handler) arkTask(c *gin.Context, operation ark.Operation) {
	done, accepted := h.BeginRequest(c, "openai")
	if !accepted {
		return
	}
	defer done()
	r := &arkRequest{h: h, c: c}
	defer gatewayhttp.RecoverOutput(c, &r.started)
	var ok bool
	if r.key, ok = keyhttp.GetAPIKeyFromContext(c); !ok {
		r.reject(http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	if r.subject, ok = authctx.GetAuthSubjectFromContext(c); !ok {
		r.reject(http.StatusInternalServerError, "api_error", "User context not found")
		return
	}
	r.log = gatewayhttp.RequestLogger(c, "handler.openai_gateway.ark_tasks", zap.Int64("user_id", r.subject.UserID), zap.Int64("api_key_id", r.key.ID), zap.Any("group_id", r.key.GroupID), zap.String("operation", string(operation)))
	if !h.Dependencies.Ensure(c, r.log) {
		return
	}
	h.BindErrors(c)
	if operation == ark.Create {
		r.create()
		return
	}
	r.access(operation)
}

func (r *arkRequest) reject(status int, kind, message string) {
	gatewayhttp.DefaultOpenAIErrorOutput().WriteError(r.c, status, kind, message)
}

// create validates and admits the request before any provider is contacted.
func (r *arkRequest) create() {
	h, c, admitted := r.h, r.c, time.Now()
	if header := c.GetHeader("Content-Type"); header != "" {
		if media, _, err := mime.ParseMediaType(header); err != nil || media != "application/json" {
			r.reject(http.StatusUnsupportedMediaType, "invalid_request_error", "Ark video tasks require application/json")
			return
		}
	}
	body, ok := gatewayhttp.ReadOperationBody(c, gatewayhttp.DefaultOpenAIErrorOutput().WriteError)
	if !ok {
		return
	}
	request, err := ark.ParseTaskRequest(body)
	if err != nil {
		r.reject(http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	r.log = r.log.With(zap.String("model", request.Model))
	gatewayhttp.ObserveOperationRequest(c, request.Model, false, true)
	_, mapping := h.Plan(c, r.key, request.Model, true)
	if review := request.ModerationBody(); len(review) > 0 && h.moderateImage(c, r.log, r.key, r.subject, request.Model, review) {
		return
	}
	releaseMedia, ok := h.AcquireImage(c, r.started)
	if !ok {
		return
	}
	if releaseMedia != nil {
		defer releaseMedia()
	}
	gatewayhttp.SetOpsLatencyMs(c, gatewayhttp.OpsAuthLatencyMsKey, time.Since(admitted).Milliseconds())
	releaseUser, ok := h.AcquireUser(c, r.subject.UserID, r.subject.Concurrency, false, &r.started, r.log)
	if !ok {
		return
	}
	if releaseUser != nil {
		defer releaseUser()
	}
	if r.fundingRejected(false) {
		return
	}
	attempt := &arkCreation{arkRequest: r, model: request.Model, routed: request.Model, body: body, mapping: mapping, created: gatewayvideo.GrokVideoPendingCreatedAtNow()}
	if mapping.Mapped && strings.TrimSpace(mapping.MappedModel) != "" {
		attempt.routed = mapping.MappedModel
	}
	attempt.finish(failover.RunRequest(c.Request.Context(), h.MaxSwitches, attempt))
}

// fundingRejected writes the refusal when the current funding source cannot pay.
func (r *arkRequest) fundingRejected(afterWait bool) bool {
	failure := r.h.FundingFailure(r.c, afterWait)
	if failure == nil {
		return false
	}
	r.log.Info("ark_tasks.billing_eligibility_check_failed", zap.Error(failure.Err))
	if failure.RetryAfter > 0 {
		r.c.Header("Retry-After", strconv.Itoa(failure.RetryAfter))
	}
	r.reject(failure.Status, failure.Code, failure.Message)
	return true
}

// access reads or deletes one task on the provider that owns it.
func (r *arkRequest) access(operation ark.Operation) {
	h, c := r.h, r.c
	gatewayhttp.ObserveOperationRequest(c, "", false, true)
	id := strings.TrimSpace(c.Param("task_id"))
	task := gatewayvideo.TaskKey{ID: ark.TaskKey(id), UserID: r.subject.UserID, KeyID: r.key.ID}
	owner, err := r.owner(task.ID)
	if err != nil || owner <= 0 || r.key == nil {
		r.log.Info("ark_tasks.owner_binding_missing", zap.Error(err))
		r.reject(http.StatusNotFound, "not_found_error", "Video task not found")
		return
	}
	releaseUser, ok := h.AcquireUser(c, r.subject.UserID, r.subject.Concurrency, false, &r.started, r.log)
	if !ok {
		return
	}
	if releaseUser != nil {
		defer releaseUser()
	}
	selected, err := h.BoundArkTask(c.Request.Context(), r.key.GroupID, owner)
	if err != nil || selected == nil || selected.Provider == nil {
		r.log.Warn("ark_tasks.bound_provider_unavailable", zap.Int64("bound_provider_id", owner), zap.Error(err))
		r.reject(http.StatusNotFound, "not_found_error", "Video task not found")
		return
	}
	target := selected.Provider
	gatewayhttp.SetOpsSelectedProvider(c, target.Record.RoutingSnapshot())
	release, ok := h.Resources.AcquireOpenAIProviderSlot(c, r.key.GroupID, "", selected, false, &r.started, r.log, nil)
	if !ok {
		return
	}
	if release != nil {
		defer release()
	}
	ctx := c.Request.Context()
	input := gatewayexchange.ArkTaskInput{Operation: operation, TaskID: id}
	// The reply names the provider's model. Show the one the client asked for.
	if pending, loadErr := h.VideoTasks.LoadGrokVideoPendingBilling(ctx, task.ID, task.UserID, task.KeyID); loadErr == nil && pending != nil {
		input.ClientModel = pending.OriginalModel
	}
	result, err := h.ForwardArkTask(ctx, c, target, input)
	if err == nil {
		if operation == ark.Status {
			r.settle(ctx, task, selected.Provider, result)
		}
		h.Selection.ReportScheduleResult(ctx, nil, target, "", true, nil, nil)
		return
	}
	r.writeFailure(err)
}

// owner restores the provider of a task. A composite key names no group on a
// read, so the group saved at creation is restored first.
func (r *arkRequest) owner(task string) (int64, error) {
	if task == "" {
		return 0, nil
	}
	if r.key.IsComposite && r.key.GroupID == nil {
		key, owner, err := r.h.resolveVideoOwner(r.c, r.key, task, r.subject.UserID)
		if err != nil {
			return 0, err
		}
		r.key = key
		return owner, nil
	}
	return r.h.VideoTasks.ResolveGrokMediaVideoRequestProvider(r.c.Request.Context(), r.key.GroupID, task, r.subject.UserID, r.key.ID)
}

// settle records the task state and charges the first completed read. The charge
// belongs to the task even when the client has already left.
func (r *arkRequest) settle(ctx context.Context, task gatewayvideo.TaskKey, target *executionProvider, result *execution.Observation) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	task.RecordState(ctx, result.VideoState)
	if result.VideoState == "completed" && result.Usage.OutputTokens <= 0 {
		r.log.Error("ark_tasks.completed_without_usage", zap.String("task", task.ID))
	}
	billable := r.h.VideoTasks.ClaimTokens(ctx, task, result, grokVideoObserver{log: r.log})
	if billable == nil {
		return
	}
	subscription, _ := gatewayhttp.SubscriptionFromContext(r.c)
	recordGrokMediaUsage(r.c, r.h, r.log, r.key, r.subject, subscription, target, billable, billable.Model, routing.GroupMappingResult{}, nil, task.ID)
}

// writeFailure ends a request whose error has not reached the client yet.
func (r *arkRequest) writeFailure(err error) {
	if gatewayhttp.FailoverClientGone(r.c) || gatewayhttp.IsResponseCommitted(r.c) || r.c.Writer.Written() {
		return
	}
	if failure, ok := errors.AsType[*failover.UpstreamFailoverError](err); ok {
		r.h.Resources.HandleFailoverExhausted(r.c, failure, false)
		return
	}
	r.log.Warn("ark_tasks.forward_failed", zap.Error(err))
	r.reject(http.StatusBadGateway, "upstream_error", "Upstream request failed")
}
