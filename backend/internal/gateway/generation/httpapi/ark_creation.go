package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
	"github.com/TokenFlux/TokenRouter/internal/egress"
	"github.com/TokenFlux/TokenRouter/internal/gateway/admission"
	"github.com/TokenFlux/TokenRouter/internal/gateway/completion"
	"github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayexchange "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi/exchange"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	gatewayvideo "github.com/TokenFlux/TokenRouter/internal/gateway/video"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
	"github.com/TokenFlux/TokenRouter/internal/upstream/ark"
)

// ark_creation.go selects a provider for one Ark task and saves its owner.
// Each candidate is priced before the request leaves, because the finished video
// is charged by tokens that are only known later. Creation itself charges nothing.

// executionProvider shortens the selected provider type in this package's ports.
type executionProvider = gatewayprovider.ExecutionProvider

// arkOutcome is the result of one creation attempt.
type arkOutcome struct {
	result *execution.Observation
	err    error
}

// arkCreation retains the admitted request across provider attempts.
type arkCreation struct {
	*arkRequest
	model   string // requested model
	routed  string // model after group mapping
	body    []byte
	mapping routing.GroupMappingResult
	created string // creation start for the end-to-end duration

	selection *gatewayprovider.SelectionResult
}

// SelectRequest picks an OpenAI-compatible provider that enables Ark tasks.
func (a *arkCreation) SelectRequest(ctx context.Context, excluded map[int64]struct{}, pin int64) (failover.Attempt[*executionProvider], error) {
	selected, _, err := a.h.Selection.SelectProvider(scheduler.WithRetryProvider(ctx, pin), a.key.GroupID, "", "", a.model, excluded,
		egress.OpenAIUpstreamTransportHTTPSSE, providercore.OpenAIEndpointCapabilityArkVideoTasks, false, false, capability.PlatformOpenAI)
	if err == nil && (selected == nil || selected.Provider == nil) {
		err = scheduler.ErrNoAvailableProviders
	}
	if err != nil {
		return failover.Attempt[*executionProvider]{}, err
	}
	a.selection = selected
	target := selected.Provider
	gatewayhttp.SetOpsSelectedProvider(a.c, target.Record.RoutingSnapshot())
	return failover.Attempt[*executionProvider]{Target: target, ProviderID: target.Record.ID, Available: true, PoolRetryLimit: target.View().GetPoolModeRetryCount()}, nil
}

// AcquireRequest waits for the selected provider's slot.
func (a *arkCreation) AcquireRequest(context.Context, *executionProvider) (func(), bool) {
	return a.h.Resources.AcquireOpenAIProviderSlot(a.c, a.key.GroupID, "", a.selection, false, &a.started, a.log, nil)
}

// ExchangeRequest rechecks funds and price, then submits the task.
func (a *arkCreation) ExchangeRequest(ctx context.Context, target *executionProvider) arkOutcome {
	if a.fundingRejected(true) {
		return arkOutcome{err: errors.New("ark task funding was rejected")}
	}
	mapped := gatewayprovider.ExecutionModelPolicy(target).Mapped(a.routed)
	billingModel := completion.OpenAIUsageBillingModel(&completion.Result{Model: a.routed, UpstreamModel: mapped}, a.mapping.ToUsageFields(gatewayhttp.ClientRequestedModel(a.c, a.model), mapped))
	if err := checkArkPrice(ctx, a.h.Prices, a.key.GroupID, billingModel); err != nil {
		gatewayhttp.MarkOpsClientBusinessLimited(a.c, gatewayhttp.OpsClientBusinessLimitedReasonLocalPolicyDenied)
		a.reject(http.StatusBadRequest, "invalid_request_error", admission.ModelPricingUnavailableMessage)
		return arkOutcome{err: err}
	}
	result, err := a.h.ForwardArkTask(ctx, a.c, target, gatewayexchange.ArkTaskInput{Operation: ark.Create, Body: a.body, Model: a.routed})
	if result != nil {
		result.BillingModel = billingModel
	}
	return arkOutcome{result: result, err: err}
}

// FinishRequest saves an accepted task or returns the failure for a switch.
func (a *arkCreation) FinishRequest(ctx context.Context, target *executionProvider, out arkOutcome) (*failover.FailureInfo, error) {
	if out.err == nil {
		// Ark has accepted paid work. Save its owner even if the client has left.
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		a.h.VideoTasks.Submit(saveCtx, gatewayvideo.Submission{
			GroupID: a.key.GroupID, UserID: a.subject.UserID, KeyID: a.key.ID, ProviderID: target.Record.ID,
			Model: a.model, OriginalModel: gatewayhttp.ClientRequestedModel(a.c, a.model), StartedAt: a.created,
		}, out.result, grokVideoObserver{log: a.log})
		a.h.Selection.ReportScheduleResult(ctx, a.selection, target, out.result.UpstreamModel, true, nil, nil)
		return nil, nil
	}
	if gatewayhttp.FailoverClientGone(a.c) {
		return nil, out.err
	}
	failure, ok := errors.AsType[*failover.UpstreamFailoverError](out.err)
	if !ok {
		return nil, out.err
	}
	a.h.Selection.ReportScheduleResult(ctx, a.selection, target, "", false, nil, failure)
	return failure.RetryFailure(), out.err
}

// RequestSwitch records that this request leaves the current provider.
func (a *arkCreation) RequestSwitch() {
	a.h.Selection.RecordOpenAIProviderSwitchForSelection(a.selection)
}

// RequestRetried has no additional observation for Ark tasks.
func (a *arkCreation) RequestRetried(int64, int, int, failover.RetryWindow) {}

// RequestSwitched logs the move to another provider.
func (a *arkCreation) RequestSwitched(id int64, status, count, limit int) {
	a.log.Warn("ark_tasks.upstream_failover_switching", zap.Int64("provider_id", id), zap.Int("upstream_status", status), zap.Int("switch_count", count), zap.Int("max_switches", limit))
}

// finish writes the terminal error of the creation loop.
func (a *arkCreation) finish(err error) {
	if err == nil || a.c.Writer.Written() {
		return
	}
	if gatewayhttp.HandleOpenAISelectionBusinessError(a.c, err, false) {
		return
	}
	if errors.Is(err, scheduler.ErrNoAvailableProviders) {
		response := gatewayhttp.DiagnoseRequestSelection(a.c, a.h.Diagnoser, a.key, a.routed, a.model, capability.PlatformOpenAI)
		if !response.ModelNotFound {
			gatewayhttp.MarkOpsRoutingCapacityLimitedIfNoAvailable(a.c, err)
		}
		a.reject(response.Status, response.ErrType, response.Message)
		return
	}
	a.writeFailure(err)
}

// checkArkPrice accepts a per-request price or a known output token price. The
// catalog prices Ark video by resolution, which token settlement cannot express,
// so such a model stays unpriced until an administrator sets a price.
func checkArkPrice(ctx context.Context, prices *billing.PriceResolver, groupID *int64, model string) error {
	resolved, err := (&admission.ModelPricing{Resolver: prices}).ResolveAndCheck(ctx, groupID, model)
	if err != nil {
		return err
	}
	switch resolved.Mode {
	case pricing.BillingModePerRequest:
		return nil
	case pricing.BillingModeToken:
		configured := resolved.ConfigPricing != nil && resolved.ConfigPricing.OutputPrice != nil
		if configured || resolved.BasePricing != nil && resolved.BasePricing.OutputPricePerToken > 0 {
			return nil
		}
	}
	return admission.ErrModelPricingRejected
}
