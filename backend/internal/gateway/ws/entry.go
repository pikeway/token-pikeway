package ws

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/tidwall/gjson"
	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayimage "github.com/TokenFlux/TokenRouter/internal/gateway/image"
	"github.com/TokenFlux/TokenRouter/internal/gateway/modeltrace"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	gatewaysession "github.com/TokenFlux/TokenRouter/internal/gateway/session"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
	"github.com/TokenFlux/TokenRouter/internal/pkg/requestcontext"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	wire "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// entry.go orchestrates admission, provider attempts, and completion for
// upgraded Responses WebSocket connections. User and provider slots are
// released between turns, while the Key request reservation stays held across a
// classified retry of the same logical request and is released after that
// request finishes.
//
// RunEntry performs first-frame prompt, model, moderation, funding, session
// isolation, and stored-history ownership checks before selecting a provider.
// Execution hooks reacquire later-turn resources, reauthenticate after user
// admission, validate stored-history references while admitting identifiers
// delivered on the current connection, preserve risk evidence by turn, and capture completion before background submission. A lost Key lease
// triggers an internal session abort that also reaches HTTP bridge work
// detached from ordinary client cancellation. Provider replacement retains
// request-record identity and requires a safe current-turn payload after a
// later failure; local policy and preemption exits keep their distinct close
// and health-reporting behavior.

// entrySession keeps connection identity independent of the currently
// selected provider. Relay input and output can access risk evidence together.
type entrySession struct {
	ports        EntryPorts
	input        EntryInput
	log          *zap.Logger
	records      *entryRequestRecords
	chain        *ResponseChain
	clientModel  string
	first        []byte
	effortPolicy routing.ReasoningEffortPolicy
	leases       entryLeases
	blocked      atomic.Bool
	stateless    atomic.Bool // the latest request disabled upstream storage
	cyberMu      sync.RWMutex
	cyberByTurn  map[int]EntryCyberSnapshot
}

// RunEntry performs upgraded connection admission, provider attempts, and
// per-turn completion through the supplied bindings. Callers supply a nonnil
// context, complete EntryKey, subject, and initialized ports after
// authenticating and reading the first client frame.
//
// Initial checks precede provider execution. The first turn owns user, Key, and
// provider reservations, and verifies same-group response ownership for any
// supplied stored-history reference; later turns reauthenticate after user
// acquisition, reacquire their own slots, and verify ownership when a supplied
// reference was not delivered on this connection. Classified provider
// retries retain the Key reservation and logical child request identity,
// release the old provider slot, and obey switch and OAuth-429 budgets.
// AfterTurn records completed connection response IDs, releases resources, and
// captures accounting or risk outcomes, skipping normal submission for local
// warmup. Later-turn failover requires a self-contained retry payload so
// replacement cannot repeat the initial request.
// @project-doc docs/architecture/gateway_request_lifecycle.md#account_selection_and_failover
func RunEntry(ctx context.Context, p EntryPorts, in EntryInput, firstMessage []byte) {
	// A lost Key turn lease signals the separate session abort, reaching HTTP
	// bridge work that detached itself from ordinary client cancellation.
	ctx, abortSession := requestcontext.WithAbort(ctx)
	defer abortSession()
	requestRecords := newEntryRequestRecords(ctx)
	defer requestRecords.close()
	apiKey, reqLog := in.Key, in.Logger
	if reqLog == nil {
		reqLog = zap.NewNop()
	}
	var err error
	if err = wirejson.ValidateRequestObject(firstMessage); err != nil {
		p.Close(1008, "invalid JSON payload")
		return
	}
	// Apply user replacements before model parsing and moderation, then rewrite
	// additional tool models with Key rules so session hashing sees the same
	// accepted first request.
	firstMessage = p.Prompt(ctx, firstMessage)
	// Normalize Codex standalone missing-call-ID outputs before model rewriting
	// and continuation coverage inspection so valid client sessions are not
	// treated as unlinked tool history.
	if normalizedFirst, normRes := requeststate.NormalizeCodexBootstrapsForClient(firstMessage, in.Codex); normRes.Changed() {
		firstMessage = normalizedFirst
		if normRes.AutomationChanged {
			reqLog.Info("openai.codex_automation_bootstrap_normalized", zap.String("normalization", "call_output_to_user_message"))
		}
		if normRes.DelegationChanged {
			reqLog.Info("openai.codex_delegation_bootstrap_normalized", zap.String("normalization", "call_output_to_user_message"))
		}
		if normRes.StandaloneChanged {
			reqLog.Info("openai.codex_standalone_output_normalized",
				zap.Int("rewritten_count", normRes.RewrittenCount),
				zap.Int("dropped_count", normRes.DroppedCount),
				zap.String("item_labels", strings.Join(normRes.ItemLabels, ",")),
			)
		}
	}
	firstMessage, err = modeltrace.RewriteAPIKeyAdditionalModels(firstMessage, apiKey.ModelMapping)
	if err != nil {
		p.Close(1008, "invalid websocket tool model")
		return
	}

	reqModel := strings.TrimSpace(gjson.GetBytes(firstMessage, "model").String())
	if reqModel == "" {
		p.Close(1008, "model is required in first response.create payload")
		return
	}
	chain := NewResponseChain(in.Codex)
	features, featureErr := chain.Inspect(firstMessage)
	if featureErr != nil {
		p.Close(1008, featureErr.Error())
		return
	}
	if features.Persistent && !apiKey.Group.AllowsOpenAIPersistent() {
		p.PolicyDenied()
		p.Close(1008, PersistentReasoningDisabledReason)
		return
	}
	ctx = requeststate.WithResponsesFeatures(ctx, features)
	clientReqModel := reqModel
	telemetry.UpdateRequest(requestRecords.next, func(record *telemetry.RequestRecord) { record.Model = clientReqModel })
	ctx, reqModel, err = p.Redirect(ctx, clientReqModel)
	if err != nil {
		p.Close(1008, err.Error())
		return
	}
	p.BindContext(ctx)
	previousResponseID := strings.TrimSpace(gjson.GetBytes(firstMessage, "previous_response_id").String())
	previousResponseIDKind := wire.ClassifyOpenAIPreviousResponseIDKind(previousResponseID)
	if previousResponseID != "" && previousResponseIDKind == "message_id" {
		p.Close(1008, "previous_response_id must be a response.id (resp_*), not a message id")
		return
	}
	// Continuation can move between providers only when each supplied tool output
	// has its call context; otherwise that output still needs the prior upstream
	// chain.
	firstMessageToolCoverage := wire.AnalyzeToolCallOutputContextCoverageBytes(firstMessage)
	previousResponseCanMove := !firstMessageToolCoverage.HasFunctionCallOutput || firstMessageToolCoverage.ContextCoversAllCallIDs
	reqLog = reqLog.With(
		zap.Bool("ws_ingress", true),
		zap.String("model", clientReqModel),
		zap.Bool("has_previous_response_id", previousResponseID != ""),
		zap.String("previous_response_id_kind", previousResponseIDKind),
	)
	p.ObserveFirst(clientReqModel, reqLog)
	firstCyber := p.CaptureCyber(firstMessage)
	if rejection := p.Moderate(ctx, reqModel, firstMessage); rejection != nil {
		p.Close(rejection.Status, rejection.Reason)
		return
	}
	// Check explicit and derived session blocks before provider admission, so a
	// previously blocked conversation ends before reserving upstream resources.
	if p.RejectBlockedSession(ctx, reqModel, firstMessage) {
		return
	}

	// Preview the same group-scoped policy used by frame normalization.
	// Keep the original bytes for usage capture and provider retries.
	var effortPolicy routing.ReasoningEffortPolicy
	if apiKey.Group != nil {
		effortPolicy = apiKey.Group.EffortPolicy
	}
	ctx, groupMappingWS, policyErr := planWebSocketTurn(ctx, p, reqModel, firstMessage, effortPolicy)
	if policyErr != nil {
		p.PolicyDenied()
		p.Close(1008, policyErr.Error())
		return
	}
	_, imageIntent := p.ImageIntent(reqModel, firstMessage, groupMappingWS)

	initialSchedulingCtx := ctx
	if imageIntent {
		// Attach the image admission scope before provider selection, so explicit
		// first-turn image intent participates in model-level rate-limit eligibility
		// for that selection.
		initialSchedulingCtx = requeststate.WithOpenAIImageGenerationIntent(initialSchedulingCtx)
	}
	if imageIntent && apiKey.Group != nil && !apiKey.Group.ImagesAllowed {
		p.FeatureDenied()
		p.Close(1008, gatewayimage.ImageGenerationPermissionMessage)
		return
	}

	session := &entrySession{
		ports: p, input: in, log: reqLog, records: requestRecords, chain: chain,
		clientModel: clientReqModel, first: firstMessage, effortPolicy: effortPolicy,
		leases:      entryLeases{ports: p, abort: abortSession},
		cyberByTurn: make(map[int]EntryCyberSnapshot),
	}
	session.storeCyber(1, firstCyber)
	defer session.leases.releaseTurn()
	if !session.ensureUser(ctx, "openai.websocket_user_slot_acquire_failed") {
		return
	}
	if err := p.Eligibility(ctx); err != nil {
		reqLog.Info("openai.websocket_billing_eligibility_check_failed", zap.Error(err))
		p.Close(1008, "billing check failed")
		return
	}
	defer session.leases.releaseKey()
	if err := session.leases.acquireKey(ctx); err != nil {
		closed := p.CloseInfo(err)
		p.Close(closed.Status, closed.Reason)
		return
	}

	sessionHash := p.SessionHash(
		firstMessage,
		EntryFallbackSeed(in.SubjectID, apiKey.ID, apiKey.GroupID),
	)

	explicitSessionHash := p.ExplicitHash(firstMessage)
	if explicitSessionHash != "" {
		if err := p.Isolate(ctx, "openai", explicitSessionHash); err != nil {
			p.Close(err.Status, err.Reason)
			return
		}
	}

	forwarded, rejection := session.authorizeRequest(ctx, firstMessage)
	if rejection != nil {
		p.Close(rejection.Status, rejection.Reason)
		return
	}
	session.first = forwarded
	ctx = p.Guardian(ctx, firstMessage, reqModel)
	session.serve(ctx, &entryRoute{
		selectionCtx: initialSchedulingCtx, mapping: groupMappingWS,
		model: reqModel, previous: previousResponseID, canMove: previousResponseCanMove,
		sessionHash: sessionHash, body: append([]byte(nil), forwarded...),
		requiresResponses: imageIntent && in.Platform == "openai",
		recovery:          failover.NewFailoverState[*failover.UpstreamFailoverError](max(in.MaxProviderSwitches, 0)),
	})
}

// authorizeRequest checks a response.create frame and notes whether its answer
// is stored upstream.
func (s *entrySession) authorizeRequest(ctx context.Context, frame []byte) ([]byte, *ClientCloseError) {
	s.stateless.Store(gjson.GetBytes(frame, "store").Type == gjson.False)
	return s.authorizeHistory(ctx, frame)
}

// authorizeHistory checks every stored-history reference in a client frame and
// returns the frame to forward. A continuation enforces isolation even when this
// connection produced the response.
func (s *entrySession) authorizeHistory(ctx context.Context, frame []byte) ([]byte, *ClientCloseError) {
	if id := strings.TrimSpace(gjson.GetBytes(frame, "previous_response_id").String()); id != "" {
		if denial := s.ports.Isolate(ctx, "openai_previous_response", scheduler.DeriveSessionHash(id)); denial != nil {
			return nil, denial
		}
	}
	forward, denial := s.ports.AuthorizeHistory(ctx, frame, s.chain.Delivered)
	if denial != nil {
		s.log.Warn("openai.websocket_request_validation_failed", zap.String("reason", denial.Reason), zap.NamedError("lookup_error", denial.Cause))
		return nil, NewClientCloseError(1008, denial.Message, nil)
	}
	return forward, nil
}

// observeDelivery records the items and resources in a frame about to reach the
// client. The connection may name them again at once. Items get no stored record
// when the latest request disabled storage, because then no other connection can
// use them; containers and files outlive the answer either way.
func (s *entrySession) observeDelivery(ctx context.Context, frame []byte) {
	items, stored := gatewaysession.DeliveredItemIDs(frame), gatewaysession.DeliveredResourceIDs(frame)
	if len(items)+len(stored) == 0 {
		return
	}
	s.chain.RecordItems(append(items, stored...))
	if !s.stateless.Load() {
		stored = append(stored, items...)
	}
	if len(stored) > 0 {
		s.ports.RecordHistory(ctx, stored)
	}
}

// storeCyber keeps the excerpt and moderation snapshot together while the
// relay processes inbound frames and upstream warnings concurrently.
func (s *entrySession) storeCyber(turn int, snapshot EntryCyberSnapshot) {
	if turn < 1 {
		return
	}
	snapshot.Excerpt = strings.TrimSpace(snapshot.Excerpt)
	s.cyberMu.Lock()
	s.cyberByTurn[turn] = snapshot
	s.cyberMu.Unlock()
}

func (s *entrySession) loadCyber(turn int) EntryCyberSnapshot {
	s.cyberMu.RLock()
	defer s.cyberMu.RUnlock()
	return s.cyberByTurn[turn]
}

func (s *entrySession) clearCyber(turn int) {
	s.cyberMu.Lock()
	delete(s.cyberByTurn, turn)
	s.cyberMu.Unlock()
}

// planWebSocketTurn previews the active client choice for provider selection.
// Replaying a later turn may change both the model and the effort. The original
// frame remains available for normalization and requested-effort attribution.
func planWebSocketTurn(ctx context.Context, p EntryPorts, model string, body []byte, policy routing.ReasoningEffortPolicy) (context.Context, routing.GroupMappingResult, error) {
	ctx, mapping := p.Plan(ctx, model)
	preview, _, err := requeststate.ApplyReasoningEffortPolicy(ctx, body, protocol.ProtocolResponsesWebSocket, mapping.MappedModel, policy)
	if err != nil {
		return ctx, mapping, err
	}
	effort := requeststate.ExtractRoutingReasoningEffortForContext(ctx, preview, protocol.ProtocolResponsesWebSocket)
	ctx = requeststate.WithRoutingReasoningEffort(ctx, effort)
	if plan, ok := requeststate.RoutePlanFromContext(ctx); ok {
		ctx = requeststate.WithRoutePlan(ctx, plan.WithReasoningEffort(effort))
	}
	return ctx, mapping, nil
}
