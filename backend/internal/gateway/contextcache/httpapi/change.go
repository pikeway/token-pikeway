package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
	"github.com/TokenFlux/TokenRouter/internal/egress"
	"github.com/TokenFlux/TokenRouter/internal/gateway/admission"
	"github.com/TokenFlux/TokenRouter/internal/gateway/contextcache"
	gatewayexecution "github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/capture"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/generatecontent"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
	"github.com/TokenFlux/TokenRouter/internal/pkg/logredact"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/gemini"
	"github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/server/clientip"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// change.go creates and extends caches, the two operations that cost money.
// Google tells the size of a cache only after storing it, so creation is priced
// afterwards and undone when the payer cannot afford it. Storage is charged for
// the whole lifetime in advance.

// maxCreateAttempts bounds how many providers one creation may try.
const maxCreateAttempts = 3

// charge is one priced cache operation.
type charge struct {
	provider *gatewayprovider.ExecutionProvider
	model    string // client model
	upstream string
	fields   routing.PricingUsageFields
	tokens   int     // tokens sent to Google
	hours    float64 // token-hours of storage bought
	at       time.Time
	started  time.Time
	body     []byte
}

// admit reads the body after taking a user slot and checking funds, so callers
// without either cannot make the gateway buffer a large upload.
func (r *request) admit() ([]byte, func(), bool) {
	release, ok := r.h.AcquireUser(r.c, r.subject.UserID, r.subject.Concurrency, false, &r.stream, r.log)
	if !ok {
		return nil, nil, false
	}
	if release == nil {
		release = func() {}
	}
	if failure := r.h.FundingFailure(r.c, false); failure != nil {
		release()
		r.failFunding(failure.Err)
		return nil, nil, false
	}
	body, ok := gatewayhttp.ReadOperationBody(r.c, func(_ *gin.Context, status int, _, message string) { r.fail(status, message) })
	if !ok {
		release()
	}
	return body, release, ok
}

func (r *request) failFunding(err error) {
	status, _, message, retry := gatewayhttp.BillingErrorDetails(err)
	if retry > 0 {
		r.c.Header("Retry-After", strconv.Itoa(retry))
	}
	r.fail(status, message)
}

// Create stores content at a provider and binds it to the calling key.
func (h *Handler) Create(c *gin.Context) {
	r, done := h.begin(c, "create")
	if r == nil {
		return
	}
	defer done()
	h.BindErrors(c)
	body, release, ok := r.admit()
	if !ok {
		return
	}
	defer release()
	body, ok = gatewayhttp.AuthorizeResources(c, h.History, gatewayhttp.HistoryCaller(r.key, r.subject.UserID), protocol.ProtocolGeminiGenerateContent, r.log, body)
	if !ok {
		return
	}
	in, err := gemini.ParseCachedContentCreate(body, time.Now(), contextcache.MaxTTL)
	if err != nil {
		r.fail(http.StatusBadRequest, err.Error())
		return
	}
	// The shared alias step reads the body, where Google puts models/ before the name.
	model := in.Model
	if mapped, matched := r.key.ResolveModelMapping(model); matched {
		model = mapped
	}
	gatewayhttp.ObserveOperationRequest(c, model, false, true)
	if decision := h.Moderate(c, r.log, r.key, r.subject, string(protocol.ProtocolGeminiGenerateContent), model, body); decision != nil && decision.Blocked {
		r.fail(gatewayhttp.ContentModerationStatus(decision), decision.Message)
		return
	}
	ctx, mapping := h.Plan(c, r.key, model, true)
	routed := model
	if mapping.Mapped {
		routed = mapping.MappedModel
	}
	r.create(ctx, in, body, model, routed, mapping)
}

// create tries providers until one stores the cache.
func (r *request) create(ctx context.Context, in *gemini.CachedContentCreate, body []byte, model, routed string, mapping routing.GroupMappingResult) {
	excluded := make(map[int64]struct{})
	var last error
	for attempts := 0; attempts < maxCreateAttempts; {
		selected, _, err := r.h.Selection.SelectProvider(ctx, r.key.GroupID, "", "", routed, excluded,
			egress.OpenAIUpstreamTransportAny, "", false, false, capability.PlatformGemini)
		if err != nil || selected == nil || selected.Provider == nil {
			if last == nil {
				r.log.Warn("gemini_cached_contents.no_provider", zap.Error(err))
				gatewayhttp.MarkOpsRoutingCapacityLimited(r.c)
				r.fail(http.StatusServiceUnavailable, "No available Gemini provider supports explicit context caching for this model")
				return
			}
			break
		}
		target := selected.Provider
		excluded[target.Record.ID] = struct{}{}
		if !generatecontent.SupportsCachedContent(target) {
			if selected.ReleaseFunc != nil {
				selected.ReleaseFunc()
			}
			continue
		}
		attempts++
		gatewayhttp.SetOpsSelectedProvider(r.c, gatewayprovider.ExecutionSnapshot(target))
		release, ok := r.h.Resources.AcquireOpenAIProviderSlot(r.c, r.key.GroupID, "", selected, false, &r.stream, r.log,
			func(status int, _, _, message string) { r.fail(status, message) })
		if !ok {
			return
		}
		retry, err := r.createAt(ctx, target, in, body, model, routed, mapping)
		if release != nil {
			release()
		}
		if !retry {
			return
		}
		last = err
	}
	r.failUpstream(last)
}

// createAt stores the cache at one provider. It returns true, with nothing
// written, when another provider may serve the request.
func (r *request) createAt(ctx context.Context, target *gatewayprovider.ExecutionProvider, in *gemini.CachedContentCreate, body []byte, model, routed string, mapping routing.GroupMappingResult) (bool, error) {
	started := time.Now()
	upstreamModel := gatewayprovider.ExecutionModelPolicy(target).UpstreamModel(ctx, routed)
	cost := charge{
		provider: target, model: model, upstream: upstreamModel, body: body, started: started, at: started,
		fields: gatewayhttp.ClientRequestedUsageFields(r.c, mapping, model, upstreamModel),
		tokens: 1, hours: 1,
	}
	// A model without a price must be refused before Google stores anything.
	if pricing.GeminiCacheStoragePrice(upstreamModel) <= 0 {
		r.fail(http.StatusBadRequest, "Model "+model+" does not support explicit context caching")
		return false, nil
	}
	if _, err := r.quote(ctx, cost); err != nil {
		r.log.Warn("gemini_cached_contents.price_missing", zap.String("model", model), zap.Error(err))
		r.fail(http.StatusBadRequest, admission.ModelPricingUnavailableMessage)
		return false, nil
	}
	id := contextcache.NewPublicID()
	stored, err := r.h.Upstream.CreateCachedContent(ctx, target, upstreamModel, "tr-"+id, in, r.c.GetHeader)
	if err != nil {
		r.log.Warn("gemini_cached_contents.create_failed", zap.Int64("provider_id", target.Record.ID), zap.Error(err))
		if retryElsewhere(err) {
			return true, err
		}
		r.failUpstream(err)
		return false, nil
	}
	if stored.Name == "" || stored.Tokens <= 0 {
		r.log.Error("gemini_cached_contents.malformed_response", zap.Int64("provider_id", target.Record.ID))
		if stored.Name != "" {
			r.discard(target, stored.Name)
		}
		r.fail(http.StatusBadGateway, "Upstream returned an invalid cached content")
		return false, nil
	}
	cost.tokens, cost.hours = stored.Tokens, contextcache.StorageTokenHours(stored.Tokens, in.TTL)
	local, cancel := r.detached()
	defer cancel()
	if err := r.hold(local, cost); err != nil {
		// Google has charged for the input. Deleting the cache saves the storage.
		r.discard(target, stored.Name)
		cost.hours = 0
		r.record(cost)
		r.failFunding(err)
		return false, nil
	}
	entry := &contextcache.Entry{
		PublicID: id, APIKeyID: r.key.ID, GroupID: *r.key.GroupID, ProviderID: target.Record.ID,
		UpstreamName: stored.Name, Model: model, UpstreamModel: upstreamModel, DisplayName: in.DisplayName,
		Tokens: stored.Tokens, Pricing: cost.fields,
		ExpireTime: contextcache.Expiration(stored.ExpireTime, time.Now().Add(in.TTL)),
	}
	if err := r.h.Caches.Create(local, entry); err != nil {
		r.log.Error("gemini_cached_contents.save_failed", zap.Error(err))
		r.discard(target, stored.Name)
		r.fail(http.StatusServiceUnavailable, internalMessage)
		return false, nil
	}
	r.record(cost)
	r.c.JSON(http.StatusOK, view(entry))
	return false, nil
}

// Update changes the lifetime of a cache and charges the storage it adds.
func (h *Handler) Update(c *gin.Context) {
	r, done := h.begin(c, "update")
	if r == nil {
		return
	}
	defer done()
	h.BindErrors(c)
	body, release, ok := r.admit()
	if !ok {
		return
	}
	defer release()
	entry := r.entry()
	if entry == nil {
		return
	}
	now := time.Now()
	ttl, err := gemini.ParseCachedContentPatch(body, c.Query("updateMask"), now, contextcache.MaxTTL)
	if err != nil {
		r.fail(http.StatusBadRequest, err.Error())
		return
	}
	gatewayhttp.ObserveOperationRequest(c, entry.Model, false, true)
	owner := r.owner(entry)
	if owner == nil {
		r.fail(http.StatusServiceUnavailable, unavailableMessage)
		return
	}
	gatewayhttp.SetOpsSelectedProvider(c, gatewayprovider.ExecutionSnapshot(owner))
	r.extend(entry, owner, ttl, now, body)
}

func (r *request) extend(entry *contextcache.Entry, owner *gatewayprovider.ExecutionProvider, ttl time.Duration, now time.Time, body []byte) {
	ctx, old, requested := r.c.Request.Context(), entry.ExpireTime, now.Add(ttl)
	cost := charge{
		provider: owner, model: entry.Model, upstream: entry.UpstreamModel, fields: entry.Pricing, body: body, started: now, at: now,
		hours: contextcache.StorageTokenHours(entry.Tokens, requested.Sub(old)),
	}
	if cost.hours > 0 {
		if err := r.hold(ctx, cost); err != nil {
			r.failFunding(err)
			return
		}
	}
	if err := r.h.Caches.Begin(ctx, entry); err != nil {
		if errors.Is(err, contextcache.ErrBusy) {
			r.fail(http.StatusConflict, "The cached content is being changed by another request")
			return
		}
		r.log.Error("gemini_cached_contents.lock_failed", zap.Error(err))
		r.fail(http.StatusServiceUnavailable, internalMessage)
		return
	}
	stored, err := r.h.Upstream.ExtendCachedContent(ctx, owner, entry.UpstreamName, ttl, r.c.GetHeader)
	local, cancel := r.detached()
	defer cancel()
	if err != nil {
		r.extendFailed(local, entry, err)
		return
	}
	entry.ExpireTime = contextcache.Expiration(stored.ExpireTime, requested)
	if err := r.h.Caches.Unlock(local, entry); err != nil {
		r.log.Error("gemini_cached_contents.update_failed", zap.Error(err))
		r.fail(http.StatusServiceUnavailable, internalMessage)
		return
	}
	if cost.hours = contextcache.StorageTokenHours(entry.Tokens, entry.ExpireTime.Sub(old)); cost.hours > 0 {
		r.record(cost)
	}
	r.c.JSON(http.StatusOK, view(entry))
}

// extendFailed ends the change when Google certainly kept the old lifetime.
// After an unclear outcome the lease runs out by itself, which keeps a retry
// from being charged for the same period while the first call may still finish.
func (r *request) extendFailed(ctx context.Context, entry *contextcache.Entry, err error) {
	r.log.Warn("gemini_cached_contents.extend_failed", zap.Int64("provider_id", entry.ProviderID), zap.Error(err))
	rejected, answered := errors.AsType[*generatecontent.CachedContentError](err)
	_, unsent := errors.AsType[*generatecontent.CachedContentPreparationError](err)
	var stateErr error
	switch {
	case answered && rejected.NotFound():
		stateErr = r.h.Caches.Delete(ctx, entry.ID)
	case unsent, answered && rejected.Status < http.StatusInternalServerError:
		stateErr = r.h.Caches.Unlock(ctx, entry)
	}
	if stateErr != nil {
		r.log.Error("gemini_cached_contents.unlock_failed", zap.Error(stateErr))
	}
	if answered && rejected.NotFound() {
		r.fail(http.StatusForbidden, notFoundMessage)
		return
	}
	r.failUpstream(err)
}

// discard removes a cache that no client will ever reference.
func (r *request) discard(target *gatewayprovider.ExecutionProvider, name string) {
	if err := r.h.Upstream.DeleteCachedContent(r.c.Request.Context(), target, name, r.c.GetHeader); err != nil {
		r.log.Error("gemini_cached_contents.discard_failed", zap.Int64("provider_id", target.Record.ID), zap.Error(err))
	}
}

// retryElsewhere reports failures of the provider rather than of the request.
// A broken connection is not among them: Google may have stored the cache.
func retryElsewhere(err error) bool {
	if _, unsent := errors.AsType[*generatecontent.CachedContentPreparationError](err); unsent {
		return true
	}
	failure, answered := errors.AsType[*generatecontent.CachedContentError](err)
	if !answered {
		return false
	}
	switch failure.Status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
		return true
	}
	return failure.Status >= http.StatusInternalServerError
}

// failUpstream explains a rejected request and hides failures of the provider.
func (r *request) failUpstream(err error) {
	failure, answered := errors.AsType[*generatecontent.CachedContentError](err)
	switch {
	case answered && failure.Status == http.StatusTooManyRequests:
		r.fail(http.StatusTooManyRequests, "Upstream rate limit exceeded, please retry later")
	case answered && !retryElsewhere(err):
		message := logredact.SanitizeUpstreamQueries(upstream.ExtractErrorMessage(failure.Body))
		if message == "" {
			message = "Upstream rejected the cached content"
		}
		r.fail(failure.Status, message)
	default:
		r.fail(http.StatusBadGateway, "Upstream request failed")
	}
}

func (r *request) hold(ctx context.Context, cost charge) error {
	base, err := r.quote(ctx, cost)
	if err != nil {
		r.log.Error("gemini_cached_contents.quote_failed", zap.Error(err))
		return billing.ErrBillingServiceUnavailable
	}
	id, _ := ctx.Value(telemetry.RequestID).(string)
	subscription, _ := gatewayhttp.SubscriptionFromContext(r.c)
	return r.h.Guard.HoldExact(ctx, admission.APICostGuardInput{
		RequestID: id, Key: r.key, Subscription: subscription, BillingModel: cost.model,
	}, base)
}

func (r *request) quote(ctx context.Context, cost charge) (float64, error) {
	return r.h.Recorder.QuoteContextCache(ctx, capture.CaptureOpenAI(ctx, r.captured(cost)))
}

func (r *request) captured(cost charge) *capture.OpenAICapture {
	subscription, _ := gatewayhttp.SubscriptionFromContext(r.c)
	return &capture.OpenAICapture{
		Result: &gatewayexecution.Observation{
			ModelIdentity:    gatewayexecution.ModelIdentity{Model: cost.model, UpstreamModel: cost.upstream},
			Usage:            openai.ForwardUsage{InputTokens: cost.tokens},
			ToolResult:       gatewayexecution.ToolResult{CacheStorageTokenHours: cost.hours},
			UpstreamEndpoint: gatewayhttp.EndpointGeminiCachedContents,
			Duration:         time.Since(cost.started),
		},
		APIKey: r.key, User: r.key.User, Provider: gatewayprovider.ExecutionCompletionRecord(cost.provider), Subscription: subscription,
		InboundEndpoint: gatewayhttp.GetInboundEndpoint(r.c), UpstreamEndpoint: gatewayhttp.EndpointGeminiCachedContents,
		UserAgent: r.c.GetHeader("User-Agent"), IPAddress: clientip.GetClientIP(r.c),
		RequestPayloadHash: billing.HashUsageRequestPayload(cost.body), APIKeyService: r.h.Resources.Quota,
		ClientSessionID: gatewayhttp.UsageSessionID(r.c), SessionResolution: gatewayhttp.SessionResolution(r.c, nil),
		PricingAt: cost.at, PricingUsageFields: cost.fields,
	}
}

// record submits the usage row and its charge.
func (r *request) record(cost charge) {
	input := capture.CaptureOpenAI(r.c.Request.Context(), r.captured(cost))
	recorder, log := r.h.Recorder, r.log
	r.h.Resources.Submission.SubmitMandatory(r.c, func(ctx context.Context) {
		if err := recorder.Record(ctx, input); err != nil {
			log.Error("gemini_cached_contents.record_usage_failed", zap.Error(err))
		}
	})
}
