package ws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	wire "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// ingress.go executes sequential Responses turns with connection affinity,
// replay history, and recovery.
// A Responses connection must retain the correct request history and upstream
// connection while later turns refer to earlier response IDs. The first
// normalized payload fixes HTTP-bridge versus pooled execution for this Run
// invocation; both paths keep the client model and requested effort with each
// forwarded turn.
//
// HTTP bridging expands ordinary replay history and a separate
// replacement-provider history from immutable item bodies. Pooled execution
// holds one lease, preferring response affinity and store-disabled session
// affinity at startup, then evaluates strict continuation before reusing it.
// Missing-response recovery and pre-output transport retry can replay a turn
// without reacquiring admission, while idle ping failure has its own
// context-coverage checks. Replay mutation is published only after required
// continuation and input edits succeed. Completion precedes affinity writes,
// and lease cleanup marks unfinished relay work broken while retaining
// independently marked transport failures.

// payloadString returns the trimmed gjson string form at key for ingress
// decisions. Missing values produce empty; this helper does not validate the
// complete document, and nonstring values can have nonempty string forms.
func payloadString(body []byte, key string) string {
	return strings.TrimSpace(gjson.GetBytes(body, key).String())
}

// Run executes the first normalized turn and every later client request through
// HTTP bridge or one held provider pool lease. State, Port, and Codec are
// required; callers serialize the session and retain immutable request bytes
// referenced by replay histories.
//
// The initial payload determines the execution path. Bridge completion updates
// separate normal and provider-failover histories; a later classified provider
// failure carries a replay-safe current request for entry replacement. Pooled
// turns preserve strict connection affinity when store is disabled and
// continuation is present. A missing-response error or pre-output transport
// failure can use its bounded recovery path while skipping repeated admission
// callbacks. Idle ping recovery separately requires sufficient tool-call
// context before dropping continuation. AfterTurn observes final local outcomes
// before affinity writes; deferred cleanup releases any held lease.
func (s *IngressSession) Run(ctx context.Context, firstMessage []byte) error {
	p, codec, o, state := s.Port, s.Codec, s.Options, s.State
	refresh := func() {
		if s.Refresh == nil {
			return
		}
		value := s.Refresh()
		o.PreviousRecovery = value.IngressPreviousResponseRecoveryEnabled
		// Convert snapshot TTL seconds into durations for subsequent affinity writes.
		o.ResponseStickyTTL = time.Duration(value.StickyResponseIDTTLSeconds) * time.Second
		o.SessionStickyTTL = time.Duration(value.StickySessionTTLSeconds) * time.Second
	}
	hooks, stateStore, groupID := s.Hooks, s.Store, s.Options.GroupID
	debugEnabled := o.Debug
	storeDisabledConnMode := o.StoreDisabledMode
	firstPayload, err := p.Parse(firstMessage, false, 1)
	if err != nil {
		return err
	}
	state.SessionHash = p.GenerateHash(firstPayload.ClientRaw)
	// Turn state and connection affinity follow the thread or session the client
	// declares. The session hash can come from the opening prompt, which other
	// conversations repeat, so a connection without a declared identity keeps
	// this state to itself.
	state.ExecutionHash = p.ExecutionHash(firstPayload.ClientRaw)
	windowID := codexWindowID(firstMessage)
	if windowID == "" {
		windowID = state.WindowID
	}
	bridge := p.ShouldBridge(firstPayload)
	// Load cached turn metadata only when no current value was supplied, letting
	// an existing handshake value remain the session's selected continuation
	// header. A bridge owns its upstream state for one connection, so it neither
	// reads nor publishes the state of a native socket.
	if !bridge && state.TurnState == "" && stateStore != nil && state.ExecutionHash != "" {
		if value, ok := stateStore.GetSessionTurnState(groupID, state.ExecutionHash); ok {
			state.TurnState = value
		}
	}
	// Recompute startup connection preference from response affinity, then
	// store-disabled session affinity when no continuation is supplied, so
	// unrelated caller preference does not select this lease.
	state.PreferredConnID = ""
	if !bridge && stateStore != nil && firstPayload.PreviousResponseID != "" {
		if value, ok := stateStore.GetResponseConn(firstPayload.PreviousResponseID); ok {
			state.PreferredConnID = value
		}
	}
	state.StoreDisabled = p.StoreDisabled(firstPayload.PayloadRaw)
	if !bridge && stateStore != nil && state.StoreDisabled && firstPayload.PreviousResponseID == "" && state.ExecutionHash != "" {
		if value, ok := stateStore.GetSessionConn(groupID, state.ExecutionHash); ok {
			state.PreferredConnID = value
		}
	}
	if bridge {
		p.Log(fmt.Sprintf(
			"ingress_ws_http_bridge_start provider_id=%d provider_type=%s payload_bytes=%d threshold_bytes=%d has_session_hash=%v store_disabled=%v",
			o.ProviderID,
			o.ProviderType,
			firstPayload.PayloadBytes,
			o.BridgeThreshold,
			state.SessionHash != "",
			state.StoreDisabled,
		))
		currentBridgePayload := firstPayload
		// Keep the first payload as the Grok session seed while later turns select
		// their routing model, so cache identity can separate model-specific history.
		grokCacheSeedPayload := firstPayload.PayloadRaw
		history := bridgeHistory{codec: codec, platform: o.Platform}
		defer history.reset()
		for turn := 1; ; turn++ {
			refresh()
			turnStartedAt := time.Now()
			if hooks != nil && hooks.TurnStarted != nil {
				hooks.TurnStarted(turn, turnStartedAt)
			}
			if turn > 1 && hooks != nil && hooks.BeforeRequest != nil {
				updatedPayload, err := hooks.BeforeRequest(turn, currentBridgePayload.PayloadRaw, currentBridgePayload.OriginalModel, currentBridgePayload.PreviousResponseID)
				if err != nil {
					return err
				}
				if len(updatedPayload) > 0 {
					currentBridgePayload.PayloadRaw = updatedPayload
					currentBridgePayload.PayloadBytes = len(updatedPayload)
					currentBridgePayload.PreviousResponseID = strings.TrimSpace(gjson.GetBytes(updatedPayload, "previous_response_id").String())
				}
			}
			if hooks != nil && hooks.BeforeTurn != nil {
				if err := hooks.BeforeTurn(turn); err != nil {
					return err
				}
			}
			p.SetRequestState(state.TurnState, state.SessionHash)
			// Strip known-invalid ciphertext from current and retained input together,
			// so replay prefix matching compares the same surviving history items.
			if invalidDigests := p.InvalidDigests(groupID, state.SessionHash); len(invalidDigests) > 0 {
				strippedPayload, strippedCount := p.StripInvalid(
					currentBridgePayload.PayloadRaw, invalidDigests, "ingress_ws_http_bridge_invalid_encrypted_lineage_strip", o.ProviderID, turn,
				)
				if strippedCount > 0 {
					currentBridgePayload.PayloadRaw = strippedPayload
					currentBridgePayload.PayloadBytes = len(strippedPayload)
				}
				history.strip(invalidDigests)
			}
			bridgePayloadRaw := currentBridgePayload.PayloadRaw

			toolOutputCoverage := wire.AnalyzeToolCallOutputContextCoverageBytes(currentBridgePayload.PayloadRaw)
			parent := currentBridgePayload.PreviousResponseID
			currentBridgePayload.NativeParent = ""
			needsBridgeReplay := parent != "" ||
				(toolOutputCoverage.HasFunctionCallOutput && !toolOutputCoverage.ContextCoversAllCallIDs)
			if unresolved := parent != history.parent; parent != "" && (unresolved || history.lost) {
				// Only this connection's replay, or the API-key provider that stored
				// the response, can resolve the parent. Without either, HTTP would
				// silently run the turn without its earlier conversation.
				if s.providerStores(ctx, currentBridgePayload.PayloadRaw, parent) {
					currentBridgePayload.NativeParent = parent
					needsBridgeReplay = false
				} else if unresolved && o.Platform != "grok" {
					return NewClientCloseError(1008, "previous_response_id cannot be resolved on this connection; resend full input without previous_response_id", nil)
				}
			}
			turnInput, historyErr := history.begin(currentBridgePayload.PayloadRaw, needsBridgeReplay)
			if historyErr != nil {
				return fmt.Errorf("build websocket http bridge replay input: %w", historyErr)
			}
			if currentBridgePayload.NativeParent != "" {
				// This connection never saw the parent's conversation, so it can
				// neither replay it later nor move the turn to another provider.
				turnInput = bridgeTurn{}
			}
			// A continuation or uncovered tool output needs the retained full input on
			// the HTTP path; install that sequence only when replay input presence is
			// known.
			if needsBridgeReplay && turnInput.replay.exists {
				updatedPayload, setInputErr := codec.SetInput(
					currentBridgePayload.PayloadRaw,
					turnInput.replay.items,
					true,
				)
				if setInputErr != nil {
					return fmt.Errorf("set websocket http bridge replay input: %w", setInputErr)
				}
				bridgePayloadRaw = updatedPayload

				p.Log(fmt.Sprintf(
					"ingress_ws_http_bridge_replay_input provider_id=%d turn=%d input_items=%d previous_response_id_present=%v has_tool_output=%v",
					o.ProviderID,
					turn,
					len(turnInput.replay.items),
					currentBridgePayload.PreviousResponseID != "",
					codec.HasOutput(currentBridgePayload.PayloadRaw),
				))
			}
			grokCacheIdentity := ""
			// Use the first request as the stable Grok session seed while deriving each
			// turn's cache identity with its current routing model, keeping
			// model-specific histories distinct.
			if o.Platform == "grok" {
				grokCacheIdentity, err = p.BridgeIdentity(grokCacheSeedPayload, currentBridgePayload.RoutingModel, turn)
				if err != nil {
					return fmt.Errorf("resolve Grok websocket cache identity: %w", err)
				}
			}
			result, bridgeErr := p.Bridge(ctx, currentBridgePayload, bridgePayloadRaw, grokCacheIdentity, turn)

			// Attach the client's pre-policy effort to the bridge result before
			// completion observes it, since HTTP execution received the already
			// normalized request body.
			if result != nil {
				result.RequestedReasoningEffort = currentBridgePayload.RequestedReasoningEffort
			}
			if hooks != nil && hooks.AfterTurn != nil {
				hooks.AfterTurn(TurnCapture{
					Turn:               turn,
					StartedAt:          turnStartedAt,
					RequestBody:        append([]byte(nil), bridgePayloadRaw...),
					OriginalModel:      currentBridgePayload.OriginalModel,
					PreviousResponseID: currentBridgePayload.PreviousResponseID,
					Result:             result,
					Err:                bridgeErr,
					PayloadSource:      "http_bridge",
				})
			}
			if bridgeErr != nil {
				// A later bridge failure cannot reuse the initial request for provider
				// replacement. Build a self-contained current payload and retain an empty
				// unsafe result for entry to reject.
				if turn > 1 && p.IsFailover(bridgeErr) {
					retryPayload, retrySafe, retryPayloadErr := codec.RetryPayload(
						currentBridgePayload.ClientRaw,
						turnInput.failover.items,
						turnInput.failover.exists,
						currentBridgePayload.OriginalModel,
					)
					if retryPayloadErr != nil {
						return fmt.Errorf("build websocket current-turn failover payload: %w", retryPayloadErr)
					}
					if !retrySafe {
						return NewCurrentTurnFailoverError(bridgeErr, nil)
					}
					retryPayload, retryPayloadErr = restoreReplayUpdate(retryPayload, currentBridgePayload.RequestedReasoningEffort)
					if retryPayloadErr != nil {
						return fmt.Errorf("restore client reasoning update: %w", retryPayloadErr)
					}
					return NewCurrentTurnFailoverError(bridgeErr, retryPayload)
				}
				return bridgeErr
			}
			if result == nil {
				return errors.New("websocket http bridge turn result is nil")
			}
			history.finish(turnInput, result)
			if currentBridgePayload.NativeParent != "" {
				history.parent = ""
			}
			// Keep the upstream turn state on this connection, then write
			// response-provider and owner records independently; local generate=false warmups omit upstream provider
			// affinity because no server-stored response exists.
			if bridgeTurnState := strings.TrimSpace(responseHeaderValue(result.ResponseHeaders, wire.CodexTurnStateHeader)); bridgeTurnState != "" {
				state.TurnState = bridgeTurnState
			}
			responseID := strings.TrimSpace(result.RequestID)
			if responseID != "" {
				// Detach session cancellation so post-bridge affinity and owner writes
				// survive a client disconnect that races completion of the bridged turn.
				persistCtx := detachedIngressBindContext(ctx)
				if stateStore != nil && !result.LocalWarmup {
					ttl := o.ResponseStickyTTL
					p.BindWarning(groupID, o.ProviderID, responseID, stateStore.BindResponseProvider(persistCtx, groupID, responseID, o.ProviderID, ttl))
				}
				p.BindOwner(persistCtx, responseID)
			}
			nextClientMessage, readErr := p.ReadClient()
			if readErr != nil {
				if p.IsDisconnect(readErr) {
					closeStatus, closeReason := p.SummarizeClose(readErr)
					p.Log(fmt.Sprintf(
						"ingress_ws_http_bridge_client_closed provider_id=%d close_status=%s close_reason=%s",
						o.ProviderID,
						closeStatus,
						p.TruncateLog(closeReason, 120),
					))
					return nil
				}
				return fmt.Errorf("read client websocket request: %w", readErr)
			}
			chainParent := responseID
			if nextFrame, nextWindow, changed := s.contextWindow(nextClientMessage, windowID); changed {
				p.Log(fmt.Sprintf("ingress_ws_http_bridge_context_window_changed provider_id=%d turn=%d action=reset_replay", o.ProviderID, turn+1))
				nextClientMessage, windowID, chainParent = nextFrame, nextWindow, ""
				history.reset()
			} else {
				windowID = nextWindow
			}
			nextPayload, parseErr := s.parseContinuation(nextClientMessage, turn+1, chainParent, true)
			if parseErr != nil {
				return parseErr
			}
			currentBridgePayload = nextPayload
		}
	}
	if err := p.OpenPool(firstPayload); err != nil {
		return err
	}
	// Permit one provider-identity recovery across this session's acquisitions;
	// mark it consumed before recovery so a failed repair cannot reopen the same
	// dial loop.
	credentialRecovered := false
	acquireTurnLease := func(turn int, preferred string, force bool, forceNew bool) (ConnLease, error) {
		for {
			lease, err := p.Acquire(turn, preferred, force, forceNew, !credentialRecovered)
			var recovery *AcquireRecoveryError
			if errors.As(err, &recovery) && !credentialRecovered {
				credentialRecovered = true
				if recoveryErr := p.RecoverAcquire(ctx); recoveryErr != nil {
					return nil, fmt.Errorf("agent identity task recovery failed: %w", recoveryErr)
				}
				continue
			}
			return lease, err
		}
	}
	currentPayload := firstPayload.PayloadRaw
	currentOriginalModel := firstPayload.OriginalModel
	currentRoutingModel := firstPayload.RoutingModel
	currentImageBillingModel := firstPayload.ImageBillingModel
	currentImageSizeTier := firstPayload.ImageSizeTier
	currentImageInputSize := firstPayload.ImageInputSize
	currentPayloadBytes := firstPayload.PayloadBytes
	currentRequestedReasoningEffort := firstPayload.RequestedReasoningEffort
	isStrictAffinityTurn := func(payload []byte) bool {
		if !state.StoreDisabled {
			return false
		}
		return strings.TrimSpace(payloadString(payload, "previous_response_id")) != ""
	}
	var sessionLease ConnLease
	sessionConnID := ""
	pinnedSessionConnID := ""
	unpinSessionConn := func(connID string) {
		connID = strings.TrimSpace(connID)
		if connID == "" || pinnedSessionConnID != connID {
			return
		}
		// Release only the locally tracked pin for this exact connection, clearing
		// its tracking before a replacement lease or ordinary release can reuse the
		// session reservation.
		p.UnpinConn(o.ProviderID, connID)
		pinnedSessionConnID = ""
	}
	pinSessionConn := func(connID string) {
		if !state.StoreDisabled {
			return
		}
		connID = strings.TrimSpace(connID)
		if connID == "" || pinnedSessionConnID == connID {
			return
		}
		// Return any older connection reservation before pinning a new one, so the
		// store-disabled session does not retain two tracked pool pins.
		if pinnedSessionConnID != "" {
			p.UnpinConn(o.ProviderID, pinnedSessionConnID)
			pinnedSessionConnID = ""
		}
		if p.PinConn(o.ProviderID, connID) {
			pinnedSessionConnID = connID
		}
	}
	// lastTurnClean records a nil Relay error, including a returned failure
	// terminal. Relay can mark the connection broken independently; cleanup also
	// marks any unfinished relay work broken before release.
	lastTurnClean := false
	releaseSessionLease := func() {
		if sessionLease == nil {
			return
		}
		// An acquired lease with unfinished or failed relay work cannot return as a
		// reusable connection; keep any earlier broken mark and dispose it on
		// release.
		if !lastTurnClean {
			sessionLease.MarkBroken()
		}
		unpinSessionConn(sessionConnID)
		sessionLease.Release()
		if debugEnabled {
			p.Debug(fmt.Sprintf(
				"ingress_ws_upstream_released provider_id=%d conn_id=%s",
				o.ProviderID,
				p.TruncateLog(sessionConnID, 64),
			))
		}
	}
	defer releaseSessionLease()

	turn := 1
	turnRetry := 0
	turnPrevRecoveryTried := false
	lastTurnFinishedAt := time.Time{}
	lastTurnResponseID := ""
	lastTurnPayload := []byte(nil)
	var lastTurnStrictState PreviousTurn
	lastTurnReplayInput := []json.RawMessage(nil)
	lastTurnReplayInputExists := false
	// A replay is complete when it holds the whole conversation. Only then can a
	// turn drop previous_response_id without losing context.
	lastTurnReplayComplete := false
	currentTurnReplayComplete := false
	currentTurnReplayInput := []json.RawMessage(nil)
	currentTurnReplayInputExists := false
	skipBeforeTurn := false
	hasCurrentOrReplayFunctionCallOutput := func(payload []byte) bool {
		if codec.HasOutput(payload) {
			return true
		}
		return currentTurnReplayInputExists && codec.ItemsHaveOutput(currentTurnReplayInput)
	}
	resetSessionLease := func(markBroken bool) {
		if sessionLease == nil {
			return
		}
		if markBroken {
			sessionLease.MarkBroken()
		}
		releaseSessionLease()
		sessionLease = nil
		sessionConnID = ""
		state.PreferredConnID = ""
	}
	// Missing-response recovery consumes one opportunity before payload mutation,
	// retains tool-dependent continuation, and skips repeated admission only after
	// both dropping the anchor and installing replay succeed.
	recoverIngressPrevResponseNotFound := func(relayErr error, turn int, connID string) bool {
		if !IsPreviousResponseNotFound(relayErr) {
			return false
		}
		if turnPrevRecoveryTried || !o.PreviousRecovery || !currentTurnReplayComplete {
			return false
		}
		// Keep continuation whenever current or replay input contains a tool output;
		// this recovery path does not use the idle-ping path's complete-call-context
		// exception when deciding whether that output can lose its anchor.
		if hasCurrentOrReplayFunctionCallOutput(currentPayload) {
			return false
		}
		if isStrictAffinityTurn(currentPayload) {
			// For strict affinity, a missing continuation point permits one replay
			// after removing previous_response_id.
			p.Log(fmt.Sprintf(
				"ingress_ws_prev_response_recovery_layer2 provider_id=%d turn=%d conn_id=%s store_disabled_conn_mode=%s action=drop_previous_response_id_retry",
				o.ProviderID,
				turn,
				p.TruncateLog(connID, 64),
				p.NormalizeLog(storeDisabledConnMode),
			))
		}
		turnPrevRecoveryTried = true
		updatedPayload, removed, dropErr := codec.DropPrevious(currentPayload)
		// A failed or ineffective anchor removal leaves the current request unchanged
		// and ends this recovery attempt; its consumed budget cannot repeat the same
		// mutation.
		if dropErr != nil || !removed {
			reason := "not_removed"
			if dropErr != nil {
				reason = "drop_error"
			}
			p.Log(fmt.Sprintf(
				"ingress_ws_prev_response_recovery_skip provider_id=%d turn=%d conn_id=%s reason=%s",
				o.ProviderID,
				turn,
				p.TruncateLog(connID, 64),
				p.NormalizeLog(reason),
			))
			return false
		}
		updatedWithInput, setInputErr := codec.SetInput(
			updatedPayload,
			currentTurnReplayInput,
			currentTurnReplayInputExists,
		)
		// Retain the current anchored payload if full-input reconstruction fails,
		// because dropping continuation without replay would lose the earlier context
		// required by this turn.
		if setInputErr != nil {
			p.Log(fmt.Sprintf(
				"ingress_ws_prev_response_recovery_skip provider_id=%d turn=%d conn_id=%s reason=set_full_input_error cause=%s",
				o.ProviderID,
				turn,
				p.TruncateLog(connID, 64),
				p.TruncateLog(setInputErr.Error(), 160),
			))
			return false
		}
		p.Log(fmt.Sprintf(
			"ingress_ws_prev_response_recovery provider_id=%d turn=%d conn_id=%s action=drop_previous_response_id retry=1",
			o.ProviderID,
			turn,
			p.TruncateLog(connID, 64),
		))
		currentPayload = updatedWithInput
		currentPayloadBytes = len(updatedWithInput)
		resetSessionLease(true)
		skipBeforeTurn = true
		return true
	}
	// Retry only one pre-output transport failure when continuation does not force
	// the held connection; preserve turn admission by skipping its callbacks after
	// resetting the broken lease.
	retryIngressTurn := func(relayErr error, turn int, connID string) bool {
		if !IsIngressTurnRetryable(relayErr) || turnRetry >= 1 {
			return false
		}
		if isStrictAffinityTurn(currentPayload) {
			p.Log(fmt.Sprintf(
				"ingress_ws_turn_retry_skip provider_id=%d turn=%d conn_id=%s reason=strict_affinity",
				o.ProviderID,
				turn,
				p.TruncateLog(connID, 64),
			))
			return false
		}
		turnRetry++
		p.Log(fmt.Sprintf(
			"ingress_ws_turn_retry provider_id=%d turn=%d retry=%d reason=%s conn_id=%s",
			o.ProviderID,
			turn,
			turnRetry,
			p.TruncateLog(IngressTurnRetryReason(relayErr), 160),
			p.TruncateLog(connID, 64),
		))
		resetSessionLease(true)
		skipBeforeTurn = true
		return true
	}
	for {
		refresh()
		turnStartedAt := time.Now()
		if hooks != nil && hooks.TurnStarted != nil {
			hooks.TurnStarted(turn, turnStartedAt)
		}
		if turn > 1 && !skipBeforeTurn && hooks != nil && hooks.BeforeRequest != nil {
			currentPreviousResponseID := payloadString(currentPayload, "previous_response_id")
			updatedPayload, err := hooks.BeforeRequest(turn, currentPayload, currentOriginalModel, currentPreviousResponseID)
			if err != nil {
				return err
			}
			if len(updatedPayload) > 0 {
				currentPayload = updatedPayload
				currentPayloadBytes = len(updatedPayload)
			}
		}
		if !skipBeforeTurn && hooks != nil && hooks.BeforeTurn != nil {
			if err := hooks.BeforeTurn(turn); err != nil {
				return err
			}
		}
		skipBeforeTurn = false
		// Strip known-invalid ciphertext from the request and replay history.
		// Both sequences must stay aligned for prefix reuse.
		if invalidDigests := p.InvalidDigests(groupID, state.SessionHash); len(invalidDigests) > 0 {
			strippedPayload, strippedCount := p.StripInvalid(
				currentPayload, invalidDigests, "ingress_ws_invalid_encrypted_lineage_strip", o.ProviderID, turn,
			)
			if strippedCount > 0 {
				currentPayload = strippedPayload
				currentPayloadBytes = len(strippedPayload)
			}
			if lastTurnReplayInputExists {
				lastTurnReplayInput, _ = codec.StripItems(lastTurnReplayInput, invalidDigests)
			}
		}
		currentPreviousResponseID := payloadString(currentPayload, "previous_response_id")
		expectedPrev := strings.TrimSpace(lastTurnResponseID)
		toolSignals := continuationSignals(codec, currentPayload)
		hasFunctionCallOutput := toolSignals.HasFunctionCallOutput
		// For a later store-disabled tool output lacking actual call context, the
		// codec may infer the last completed response ID so upstream can associate
		// its call_id.
		if codec.ShouldInfer(
			state.StoreDisabled,
			turn,
			toolSignals,
			currentPreviousResponseID,
			expectedPrev,
		) {
			updatedPayload, setPrevErr := codec.SetPrevious(currentPayload, expectedPrev)
			// Inference failure is logged while retaining the supplied request bytes,
			// allowing the normal protocol path to handle its available continuation and
			// tool context.
			if setPrevErr != nil {
				p.Log(fmt.Sprintf(
					"ingress_ws_function_call_output_prev_infer_skip provider_id=%d turn=%d conn_id=%s reason=set_previous_response_id_error cause=%s expected_previous_response_id=%s",
					o.ProviderID,
					turn,
					p.TruncateLog(sessionConnID, 64),
					p.TruncateLog(setPrevErr.Error(), 160),
					p.TruncateLog(expectedPrev, 64),
				))
			} else {
				currentPayload = updatedPayload
				currentPayloadBytes = len(updatedPayload)
				currentPreviousResponseID = expectedPrev
				p.Log(fmt.Sprintf(
					"ingress_ws_function_call_output_prev_infer provider_id=%d turn=%d conn_id=%s action=set_previous_response_id previous_response_id=%s",
					o.ProviderID,
					turn,
					p.TruncateLog(sessionConnID, 64),
					p.TruncateLog(expectedPrev, 64),
				))
			}
		}
		nextReplayInput, nextReplayInputExists, replayInputErr := codec.Build(
			lastTurnReplayInput,
			lastTurnReplayInputExists,
			currentPayload,
			currentPreviousResponseID != "",
		)
		// Unavailable replay does not erase the direct request: clear optional
		// recovery history and forward current bytes, limiting later recovery to the
		// context that remains known.
		if replayInputErr != nil {
			p.Log(fmt.Sprintf(
				"ingress_ws_replay_input_skip provider_id=%d turn=%d conn_id=%s reason=build_error cause=%s",
				o.ProviderID,
				turn,
				p.TruncateLog(sessionConnID, 64),
				p.TruncateLog(replayInputErr.Error(), 160),
			))
			currentTurnReplayInput = nil
			currentTurnReplayInputExists = false
		} else {
			currentTurnReplayInput = nextReplayInput
			currentTurnReplayInputExists = nextReplayInputExists
		}
		currentTurnReplayComplete = replayInputErr == nil && (currentPreviousResponseID == "" ||
			(lastTurnReplayComplete && currentPreviousResponseID == expectedPrev))
		replayHasFunctionCallOutput := currentTurnReplayInputExists &&
			codec.ItemsHaveOutput(currentTurnReplayInput)
		hasFunctionCallOutput = hasFunctionCallOutput || replayHasFunctionCallOutput
		// Strict store-disabled continuation compares the last accepted non-input
		// context. Any current or replay tool output forces retention so removing the
		// anchor cannot orphan its call.
		if state.StoreDisabled && turn > 1 && currentPreviousResponseID != "" {
			shouldKeepPreviousResponseID := false
			strictReason := ""
			var strictErr error
			if lastTurnStrictState != nil {
				shouldKeepPreviousResponseID, strictReason, strictErr = lastTurnStrictState.Keep(
					currentPayload,
					lastTurnResponseID,
					hasFunctionCallOutput,
				)
			} else {
				shouldKeepPreviousResponseID, strictReason, strictErr = codec.KeepPrevious(
					lastTurnPayload,
					currentPayload,
					lastTurnResponseID,
					hasFunctionCallOutput,
				)
			}
			// A comparison failure does not establish safe reconstruction, so keep the
			// supplied continuation and log the unavailable strict-evaluation reason.
			if strictErr != nil {
				p.Log(fmt.Sprintf(
					"ingress_ws_prev_response_strict_eval provider_id=%d turn=%d conn_id=%s action=keep_previous_response_id reason=%s cause=%s previous_response_id=%s expected_previous_response_id=%s has_function_call_output=%v",
					o.ProviderID,
					turn,
					p.TruncateLog(sessionConnID, 64),
					p.NormalizeLog(strictReason),
					p.TruncateLog(strictErr.Error(), 160),
					p.TruncateLog(currentPreviousResponseID, 64),
					p.TruncateLog(expectedPrev, 64),
					hasFunctionCallOutput,
				))
			} else if !shouldKeepPreviousResponseID && !currentTurnReplayComplete {
				p.Log(fmt.Sprintf(
					"ingress_ws_prev_response_strict_eval provider_id=%d turn=%d conn_id=%s action=keep_previous_response_id reason=%s drop_reason=incomplete_replay_history",
					o.ProviderID,
					turn,
					p.TruncateLog(sessionConnID, 64),
					p.NormalizeLog(strictReason),
				))
			} else if !shouldKeepPreviousResponseID {
				// Publish a full unanchored request only after both anchor removal and
				// input installation succeed; either mutation failure keeps the original
				// continuation bytes.
				updatedPayload, removed, dropErr := codec.DropPrevious(currentPayload)
				if dropErr != nil || !removed {
					dropReason := "not_removed"
					if dropErr != nil {
						dropReason = "drop_error"
					}
					p.Log(fmt.Sprintf(
						"ingress_ws_prev_response_strict_eval provider_id=%d turn=%d conn_id=%s action=keep_previous_response_id reason=%s drop_reason=%s previous_response_id=%s expected_previous_response_id=%s has_function_call_output=%v",
						o.ProviderID,
						turn,
						p.TruncateLog(sessionConnID, 64),
						p.NormalizeLog(strictReason),
						p.NormalizeLog(dropReason),
						p.TruncateLog(currentPreviousResponseID, 64),
						p.TruncateLog(expectedPrev, 64),
						hasFunctionCallOutput,
					))
				} else {
					updatedWithInput, setInputErr := codec.SetInput(
						updatedPayload,
						currentTurnReplayInput,
						currentTurnReplayInputExists,
					)
					if setInputErr != nil {
						p.Log(fmt.Sprintf(
							"ingress_ws_prev_response_strict_eval provider_id=%d turn=%d conn_id=%s action=keep_previous_response_id reason=%s drop_reason=set_full_input_error previous_response_id=%s expected_previous_response_id=%s cause=%s has_function_call_output=%v",
							o.ProviderID,
							turn,
							p.TruncateLog(sessionConnID, 64),
							p.NormalizeLog(strictReason),
							p.TruncateLog(currentPreviousResponseID, 64),
							p.TruncateLog(expectedPrev, 64),
							p.TruncateLog(setInputErr.Error(), 160),
							hasFunctionCallOutput,
						))
					} else {
						currentPayload = updatedWithInput
						currentPayloadBytes = len(updatedWithInput)
						p.Log(fmt.Sprintf(
							"ingress_ws_prev_response_strict_eval provider_id=%d turn=%d conn_id=%s action=drop_previous_response_id_full_create reason=%s previous_response_id=%s expected_previous_response_id=%s has_function_call_output=%v",
							o.ProviderID,
							turn,
							p.TruncateLog(sessionConnID, 64),
							p.NormalizeLog(strictReason),
							p.TruncateLog(currentPreviousResponseID, 64),
							p.TruncateLog(expectedPrev, 64),
							hasFunctionCallOutput,
						))
						currentPreviousResponseID = ""
					}
				}
			}
		}
		forcePreferredConn := isStrictAffinityTurn(currentPayload)
		if sessionLease == nil {
			// Bypass idle pool reuse when retrying a pre-execution transport failure so a
			// batch of expired prewarmed sockets cannot consume the single retry budget.
			forceNewConn := turnRetry > 0 && !forcePreferredConn
			acquiredLease, acquireErr := acquireTurnLease(turn, state.PreferredConnID, forcePreferredConn, forceNewConn)
			if acquireErr != nil {
				return fmt.Errorf("acquire upstream websocket: %w", acquireErr)
			}
			sessionLease = acquiredLease
			sessionConnID = strings.TrimSpace(sessionLease.ConnID())
			if state.StoreDisabled {
				pinSessionConn(sessionConnID)
			} else {
				unpinSessionConn(sessionConnID)
			}
		}
		// Health-check a reused lease between turns immediately when asynchronous peer
		// closure was already observed, or after PreflightPingIdle when idle ping is supported.
		leaseUnhealthy := turn > 1 && sessionLease != nil && !sessionLease.IsHealthy() && turnRetry == 0
		shouldPreflightPing := leaseUnhealthy || (turn > 1 && sessionLease != nil && sessionLease.SupportsIdlePingWithoutReader() && turnRetry == 0)
		if !leaseUnhealthy && shouldPreflightPing && o.PreflightPingIdle > 0 && !lastTurnFinishedAt.IsZero() {
			if time.Since(lastTurnFinishedAt) < o.PreflightPingIdle {
				shouldPreflightPing = false
			}
		}
		if shouldPreflightPing {
			pingErr := sessionLease.PingWithTimeout(o.HealthCheckTimeout)
			if pingErr == nil && leaseUnhealthy {
				pingErr = errors.New("upstream websocket closed while idle")
			}
			if pingErr != nil {
				p.Log(fmt.Sprintf(
					"ingress_ws_upstream_preflight_ping_fail provider_id=%d turn=%d conn_id=%s cause=%s",
					o.ProviderID,
					turn,
					p.TruncateLog(sessionConnID, 64),
					p.TruncateLog(pingErr.Error(), 160),
				))
				if forcePreferredConn {
					// Ping recovery has its own context-coverage gate, independent of the
					// missing-response recovery setting. A forced continuation cannot move
					// safely unless replay covers every required tool call.
					// Tool outputs need previous_response_id to recover their calls from the chain,
					// unless replay input supplies every matching function call.
					// Only that complete context makes dropping the continuation safe.
					hasFCOutput := hasFunctionCallOutput
					hasReplayToolContext := hasFCOutput &&
						currentTurnReplayInputExists &&
						codec.ItemsCoverOutput(currentTurnReplayInput)
					if !turnPrevRecoveryTried && currentPreviousResponseID != "" && currentTurnReplayComplete && (!hasFCOutput || hasReplayToolContext) {
						updatedPayload, removed, dropErr := codec.DropPrevious(currentPayload)
						if dropErr != nil || !removed {
							reason := "not_removed"
							if dropErr != nil {
								reason = "drop_error"
							}
							p.Log(fmt.Sprintf(
								"ingress_ws_preflight_ping_recovery_skip provider_id=%d turn=%d conn_id=%s reason=%s previous_response_id=%s",
								o.ProviderID,
								turn,
								p.TruncateLog(sessionConnID, 64),
								p.NormalizeLog(reason),
								p.TruncateLog(currentPreviousResponseID, 64),
							))
						} else {
							updatedWithInput, setInputErr := codec.SetInput(
								updatedPayload,
								currentTurnReplayInput,
								currentTurnReplayInputExists,
							)
							if setInputErr != nil {
								p.Log(fmt.Sprintf(
									"ingress_ws_preflight_ping_recovery_skip provider_id=%d turn=%d conn_id=%s reason=set_full_input_error previous_response_id=%s cause=%s",
									o.ProviderID,
									turn,
									p.TruncateLog(sessionConnID, 64),
									p.TruncateLog(currentPreviousResponseID, 64),
									p.TruncateLog(setInputErr.Error(), 160),
								))
							} else {
								p.Log(fmt.Sprintf(
									"ingress_ws_preflight_ping_recovery provider_id=%d turn=%d conn_id=%s action=drop_previous_response_id_retry previous_response_id=%s has_function_call_output=%v has_replay_tool_context=%v",
									o.ProviderID,
									turn,
									p.TruncateLog(sessionConnID, 64),
									p.TruncateLog(currentPreviousResponseID, 64),
									hasFCOutput,
									hasReplayToolContext,
								))
								turnPrevRecoveryTried = true
								currentPayload = updatedWithInput
								currentPayloadBytes = len(updatedWithInput)
								resetSessionLease(true)
								skipBeforeTurn = true
								continue
							}
						}
					}
					if hasFCOutput && currentPreviousResponseID != "" {
						reason := "function_call_output_missing_replay_context"
						if hasReplayToolContext {
							reason = "function_call_output_replay_not_applied"
						}
						p.Log(fmt.Sprintf(
							"ingress_ws_preflight_ping_recovery_skip provider_id=%d turn=%d conn_id=%s reason=%s action=fail_close previous_response_id=%s has_replay_tool_context=%v",
							o.ProviderID,
							turn,
							p.TruncateLog(sessionConnID, 64),
							reason,
							p.TruncateLog(currentPreviousResponseID, 64),
							hasReplayToolContext,
						))
					}
					resetSessionLease(true)
					return NewClientCloseError(
						1008,
						"upstream continuation connection is unavailable; please restart the conversation",
						pingErr,
					)
				}
				// An ordinary failed idle ping permits a new compatible lease, so discard
				// the broken transport and acquire again before forwarding this
				// still-admitted turn.
				resetSessionLease(true)

				acquiredLease, acquireErr := acquireTurnLease(turn, state.PreferredConnID, forcePreferredConn, false)
				if acquireErr != nil {
					return fmt.Errorf("acquire upstream websocket after preflight ping fail: %w", acquireErr)
				}
				sessionLease = acquiredLease
				sessionConnID = strings.TrimSpace(sessionLease.ConnID())
				if state.StoreDisabled {
					pinSessionConn(sessionConnID)
				}
			}
		}
		if sessionLease.InitializedWithoutWebSearch() && wire.DeclaresWebSearch(currentPayload) {
			// The Codex endpoint fixes hosted search support with the first request
			// of a socket, so a turn that adds search moves to a new one.
			fullPayload, safe, retryErr := codec.RetryPayload(currentPayload, currentTurnReplayInput, currentTurnReplayInputExists, "")
			if retryErr != nil {
				return fmt.Errorf("rebuild websocket input for web search activation: %w", retryErr)
			}
			if !safe || !currentTurnReplayComplete {
				return NewClientCloseError(1008, "web search activation requires complete input history; please reconnect with full input", nil)
			}
			p.Log(fmt.Sprintf("ingress_ws_web_search_activation provider_id=%d turn=%d action=reconnect", o.ProviderID, turn))
			resetSessionLease(true)
			acquiredLease, acquireErr := acquireTurnLease(turn, "", false, true)
			if acquireErr != nil {
				return fmt.Errorf("acquire upstream websocket for web search activation: %w", acquireErr)
			}
			sessionLease = acquiredLease
			sessionConnID = strings.TrimSpace(sessionLease.ConnID())
			pinSessionConn(sessionConnID)
			currentPayload = fullPayload
			currentPayloadBytes = len(fullPayload)
			currentPreviousResponseID = ""
		}
		connID := sessionConnID
		if currentPreviousResponseID != "" {
			chainedFromLast := expectedPrev != "" && currentPreviousResponseID == expectedPrev
			currentPreviousResponseIDKind := codec.ClassifyPrevious(currentPreviousResponseID)
			p.Log(fmt.Sprintf(
				"ingress_ws_turn_chain provider_id=%d turn=%d conn_id=%s previous_response_id=%s previous_response_id_kind=%s last_turn_response_id=%s chained_from_last=%v preferred_conn_id=%s header_session_id=%s header_conversation_id=%s has_turn_state=%v turn_state_len=%d has_prompt_cache_key=%v store_disabled=%v",
				o.ProviderID,
				turn,
				p.TruncateLog(connID, 64),
				p.TruncateLog(currentPreviousResponseID, 64),
				p.NormalizeLog(currentPreviousResponseIDKind),
				p.TruncateLog(expectedPrev, 64),
				chainedFromLast,
				p.TruncateLog(state.PreferredConnID, 64),
				p.Header("session_id"),
				p.Header("conversation_id"),
				state.TurnState != "",
				len(state.TurnState),
				payloadString(currentPayload, "prompt_cache_key") != "",
				state.StoreDisabled,
			))
		}

		result, relayErr := p.Relay(turn, sessionLease, ClientPayload{PayloadRaw: currentPayload, PayloadBytes: currentPayloadBytes, OriginalModel: currentOriginalModel, RoutingModel: currentRoutingModel, ImageBillingModel: currentImageBillingModel, ImageSizeTier: currentImageSizeTier, ImageInputSize: currentImageInputSize, RequestedReasoningEffort: currentRequestedReasoningEffort, PreviousRecoverable: !turnPrevRecoveryTried && currentTurnReplayComplete && !hasCurrentOrReplayFunctionCallOutput(currentPayload)})
		if relayErr != nil {
			// Try bounded local recovery before reporting final completion, preserving
			// the same admission resources and logical turn while its transport is
			// replaced.
			lastTurnClean = false
			if recoverIngressPrevResponseNotFound(relayErr, turn, connID) {
				continue
			}
			if retryIngressTurn(relayErr, turn, connID) {
				continue
			}
			finalErr := relayErr
			if unwrapped := errors.Unwrap(relayErr); unwrapped != nil {
				finalErr = unwrapped
			}
			if hooks != nil && hooks.AfterTurn != nil {
				hooks.AfterTurn(TurnCapture{
					Turn:               turn,
					StartedAt:          turnStartedAt,
					RequestBody:        append([]byte(nil), currentPayload...),
					OriginalModel:      currentOriginalModel,
					PreviousResponseID: currentPreviousResponseID,
					Result:             result,
					Err:                finalErr,
					PayloadSource:      "ctx_pool",
				})
			}
			sessionLease.MarkBroken()
			return finalErr
		}
		turnRetry = 0
		turnPrevRecoveryTried = false
		lastTurnFinishedAt = time.Now()
		lastTurnClean = true
		if hooks != nil && hooks.AfterTurn != nil {
			hooks.AfterTurn(TurnCapture{
				Turn:               turn,
				StartedAt:          turnStartedAt,
				RequestBody:        append([]byte(nil), currentPayload...),
				OriginalModel:      currentOriginalModel,
				PreviousResponseID: currentPreviousResponseID,
				Result:             result,
				PayloadSource:      "ctx_pool",
			})
		}
		if result == nil {
			return errors.New("websocket turn result is nil")
		}
		responseID := strings.TrimSpace(result.RequestID)
		lastTurnResponseID = responseID
		// Keep shared references to immutable request and replay bodies.
		// Combine allocates a new slice array when adding collected output.
		lastTurnReplayInput = currentTurnReplayInput
		lastTurnReplayInputExists = currentTurnReplayInputExists
		replayOutput, replayOutputExists := result.WSReplayInput()
		fullOutput := result.WSProviderFailoverReplayInput()
		if sessionLease.InitializedWithoutWebSearch() {
			// Moving to a socket with search needs the complete conversation.
			replayOutput, replayOutputExists = fullOutput, len(fullOutput) > 0
		}
		if replayOutputExists {
			lastTurnReplayInput = codec.Combine(lastTurnReplayInput, replayOutput)
			lastTurnReplayInputExists = true
		}
		lastTurnReplayComplete = currentTurnReplayComplete && len(fullOutput) == len(replayOutput) && result.UpstreamTerminalEvent != "error"
		nextStrictState, strictStateErr := codec.BuildStrict(currentPayload)
		if strictStateErr != nil {
			lastTurnStrictState = nil
			// Keep immutable full request bytes when compact comparison state cannot be
			// built, so the next turn can use the codec's raw-payload strict comparison
			// path.
			lastTurnPayload = currentPayload
			p.Log(fmt.Sprintf(
				"ingress_ws_prev_response_strict_state_skip provider_id=%d turn=%d conn_id=%s reason=build_error cause=%s",
				o.ProviderID,
				turn,
				p.TruncateLog(connID, 64),
				p.TruncateLog(strictStateErr.Error(), 160),
			))
		} else {
			// Successful construction selects its returned comparison state and releases
			// full request bytes. A nil returned state therefore leaves no raw-payload
			// comparison source for the next turn.
			lastTurnStrictState = nextStrictState
			lastTurnPayload = nil
		}

		// Write response-to-provider, response-to-connection, and owner observations
		// after completion. Synthetic local warmups omit provider and connection
		// affinity because no upstream response state exists, while user ownership
		// still records unconditionally.
		if responseID != "" {
			// Detach session cancellation so turns drained after a mid-stream client
			// disconnect still persist shared provider affinity and user ownership.
			persistCtx := detachedIngressBindContext(ctx)
			if stateStore != nil && !result.LocalWarmup {
				ttl := o.ResponseStickyTTL
				p.BindWarning(groupID, o.ProviderID, responseID, stateStore.BindResponseProvider(persistCtx, groupID, responseID, o.ProviderID, ttl))
				stateStore.BindResponseConn(responseID, connID, ttl)
			}
			p.BindOwner(persistCtx, responseID)
		}
		if stateStore != nil && state.StoreDisabled && state.ExecutionHash != "" {
			stateStore.BindSessionConn(groupID, state.ExecutionHash, connID, o.SessionStickyTTL)
		}
		if connID != "" {
			state.PreferredConnID = connID
		}

		nextClientMessage, readErr := p.ReadClient()
		if readErr != nil {
			if p.IsDisconnect(readErr) {
				closeStatus, closeReason := p.SummarizeClose(readErr)
				p.Log(fmt.Sprintf(
					"ingress_ws_client_closed provider_id=%d conn_id=%s close_status=%s close_reason=%s",
					o.ProviderID,
					p.TruncateLog(connID, 64),
					closeStatus,
					p.TruncateLog(closeReason, 120),
				))
				return nil
			}
			return fmt.Errorf("read client websocket request: %w", readErr)
		}

		if nextFrame, nextWindow, changed := s.contextWindow(nextClientMessage, windowID); changed {
			p.Log(fmt.Sprintf("ingress_ws_context_window_changed provider_id=%d turn=%d conn_id=%s action=break_previous_response_chain", o.ProviderID, turn+1, p.TruncateLog(connID, 64)))
			nextClientMessage, windowID, responseID = nextFrame, nextWindow, ""
			lastTurnResponseID = ""
			lastTurnPayload = nil
			lastTurnStrictState = nil
			lastTurnReplayInput = nil
			lastTurnReplayInputExists = false
			lastTurnReplayComplete = false
		} else {
			windowID = nextWindow
		}
		nextPayload, parseErr := s.parseContinuation(nextClientMessage, turn+1, responseID, false)
		if parseErr != nil {
			return parseErr
		}
		p.UpdateHeaders(nextPayload, state.TurnState)

		if nextPayload.PreviousResponseID != "" {
			expectedPrev := strings.TrimSpace(lastTurnResponseID)
			chainedFromLast := expectedPrev != "" && nextPayload.PreviousResponseID == expectedPrev
			nextPreviousResponseIDKind := codec.ClassifyPrevious(nextPayload.PreviousResponseID)
			p.Log(fmt.Sprintf(
				"ingress_ws_next_turn_chain provider_id=%d turn=%d next_turn=%d conn_id=%s previous_response_id=%s previous_response_id_kind=%s last_turn_response_id=%s chained_from_last=%v has_prompt_cache_key=%v store_disabled=%v",
				o.ProviderID,
				turn,
				turn+1,
				p.TruncateLog(connID, 64),
				p.TruncateLog(nextPayload.PreviousResponseID, 64),
				p.NormalizeLog(nextPreviousResponseIDKind),
				p.TruncateLog(expectedPrev, 64),
				chainedFromLast,
				nextPayload.PromptCacheKey != "",
				state.StoreDisabled,
			))
		}
		if stateStore != nil && nextPayload.PreviousResponseID != "" {
			if stickyConnID, ok := stateStore.GetResponseConn(nextPayload.PreviousResponseID); ok {
				// Keep the currently held lease when cached response affinity points
				// elsewhere; this loop does not transfer an active session to that cached
				// connection.
				if sessionConnID != "" && stickyConnID != "" && stickyConnID != sessionConnID {
					p.Log(fmt.Sprintf(
						"ingress_ws_keep_session_conn provider_id=%d turn=%d conn_id=%s sticky_conn_id=%s previous_response_id=%s",
						o.ProviderID,
						turn,
						p.TruncateLog(sessionConnID, 64),
						p.TruncateLog(stickyConnID, 64),
						p.TruncateLog(nextPayload.PreviousResponseID, 64),
					))
				} else {
					state.PreferredConnID = stickyConnID
				}
			}
		}
		currentPayload = nextPayload.PayloadRaw
		currentOriginalModel = nextPayload.OriginalModel
		currentRoutingModel = nextPayload.RoutingModel
		currentImageBillingModel = nextPayload.ImageBillingModel
		currentImageSizeTier = nextPayload.ImageSizeTier
		currentImageInputSize = nextPayload.ImageInputSize
		currentPayloadBytes = nextPayload.PayloadBytes
		currentRequestedReasoningEffort = nextPayload.RequestedReasoningEffort
		state.StoreDisabled = p.StoreDisabled(currentPayload)
		if !state.StoreDisabled {
			unpinSessionConn(sessionConnID)
		}
		turn++
	}
}

// codexWindowID returns the context window a Codex frame declares, or empty.
func codexWindowID(body []byte) string {
	if id := payloadString(body, "client_metadata.x-codex-window-id"); id != "" {
		return id
	}
	return metadataWindowID(payloadString(body, "client_metadata.x-codex-turn-metadata"))
}

// metadataWindowID reads the window from Codex turn metadata.
func metadataWindowID(metadata string) string {
	return strings.TrimSpace(gjson.Get(metadata, "window_id").String())
}

// contextWindow breaks the response chain when Codex starts a new context
// window. A new window is a new conversation root, but its first WebSocket frame
// can still carry the previous window's response ID.
func (s *IngressSession) contextWindow(body []byte, last string) ([]byte, string, bool) {
	window := codexWindowID(body)
	if window == "" {
		return body, last, false
	}
	if last == "" || window == last {
		return body, window, false
	}
	// A frame that cannot be edited is malformed; the parser rejects it.
	if updated, removed, err := s.Codec.DropPrevious(body); err == nil && removed {
		body = updated
	}
	return body, window, true
}

// providerStores reports that parent was created by this API-key provider and
// kept there, so the provider itself can continue it over HTTP.
func (s *IngressSession) providerStores(ctx context.Context, payload []byte, parent string) bool {
	if s.Store == nil || s.Options.Platform != "openai" || s.Options.ProviderType != "apikey" || s.Port.StoreDisabled(payload) {
		return false
	}
	id, err := s.Store.GetResponseProvider(ctx, s.Options.GroupID, parent)
	return err == nil && id == s.Options.ProviderID
}

// detachedIngressBindContext preserves context values while detaching session
// cancellation so response affinity and owner writes succeed after disconnect.
func detachedIngressBindContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return context.WithoutCancel(ctx)
}

// canonicalHeaderKey formats an ASCII HTTP header name into canonical MIME
// header casing without importing net/http into the core package.
func canonicalHeaderKey(name string) string {
	buf := make([]byte, len(name))
	upper := true
	for i := range len(name) {
		c := name[i]
		if upper && c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		} else if !upper && c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
		upper = c == '-'
	}
	return string(buf)
}

// responseHeaderValue returns the first header value matching name
// case-insensitively without importing net/http into the core package.
// It prefers canonical HTTP header casing and exact key lookup before scanning
// remaining keys, and returns empty when headers is nil or no non-empty value
// slice matches.
func responseHeaderValue(headers map[string][]string, name string) string {
	if len(headers) == 0 {
		return ""
	}
	if canonical := canonicalHeaderKey(name); canonical != "" {
		if values := headers[canonical]; len(values) > 0 {
			return values[0]
		}
	}
	if values := headers[name]; len(values) > 0 {
		return values[0]
	}
	for key, values := range headers {
		if strings.EqualFold(key, name) && len(values) > 0 {
			return values[0]
		}
	}
	return ""
}

// parseContinuation exposes an inferred tool parent to the same policy and
// metadata readers that process an explicit previous_response_id. Callers
// supply the last completed ID and the active sequential transport. A plain
// request without a tool dependency keeps its independent reasoning choice.
//
// The HTTP bridge replays the latest input when a result lacks its call,
// while a pooled connection can infer a missing anchor under store=false.
// Both decisions normally occur after admission. When the parent selected a
// reasoning override, establish the same anchor before normalization so
// admission cannot inspect the pinned root and then forward an updated mode.
func (s *IngressSession) parseContinuation(body []byte, turn int, parent string, bridge bool) (ClientPayload, error) {
	if s.Hooks == nil || s.Hooks.Chain == nil || parent == "" {
		return s.Port.Parse(body, true, turn)
	}
	last, _ := s.Hooks.Chain.Lookup(parent)
	previous := payloadString(body, "previous_response_id")
	if previous != "" {
		// The bridge only holds the latest replay sequence. Mixing another
		// branch's permission with that sequence could silently switch reasoning.
		if bridge && previous != parent {
			requested, _ := s.Hooks.Chain.Lookup(previous)
			if last.Effective != requested.Effective {
				return ClientPayload{}, NewClientCloseError(1008, "reasoning history unavailable for this response, replay the full input", nil)
			}
		}
		return s.Port.Parse(body, true, turn)
	}
	if last.Effective == "" {
		return s.Port.Parse(body, true, turn)
	}
	var infer bool
	if bridge {
		coverage := wire.AnalyzeToolCallOutputContextCoverageBytes(body)
		infer = coverage.HasFunctionCallOutput && !coverage.ContextCoversAllCallIDs
	} else {
		infer = s.Codec.ShouldInfer(s.State.StoreDisabled, turn, continuationSignals(s.Codec, body), "", parent)
	}
	if !infer {
		return s.Port.Parse(body, true, turn)
	}
	// Validate the original shape before adding an inferred field. Otherwise
	// a byte patch could hide an ambiguous key from the normal parser.
	if err := wirejson.ValidateRequestObject(body); err != nil {
		return ClientPayload{}, NewClientCloseError(1008, "invalid websocket request payload", err)
	}
	anchored, err := s.Codec.SetPrevious(body, parent)
	if err != nil {
		return ClientPayload{}, NewClientCloseError(1008, "cannot restore tool continuation", err)
	}
	return s.Port.Parse(anchored, true, turn)
}

// continuationSignals applies the pooled transport's output and context
// rules before admission and again after normalization. Missing or malformed
// input retains the codec's coarse observation until request validation.
func continuationSignals(codec ReplayCodec, body []byte) wire.ToolContinuationSignals {
	signals := wire.ToolContinuationSignals{HasFunctionCallOutput: codec.HasOutput(body)}
	if signals.HasFunctionCallOutput {
		var decoded map[string]any
		// Use detailed call IDs when decoding succeeds. Otherwise retain the
		// earlier output observation for the existing continuation inference rule.
		if err := json.Unmarshal(body, &decoded); err == nil {
			return wire.AnalyzeToolContinuationSignals(decoded)
		}
	}
	return signals
}

// restoreReplayUpdate restores only the active effort in expanded history.
// The root comes from ClientRaw, but merged input contains the old provider's
// admitted configuration updates. The replacement applies policy to client
// values, including an update inherited from an earlier turn.
func restoreReplayUpdate(payload []byte, requested *string) ([]byte, error) {
	if requested == nil || protocol.NormalizeReasoningEffort(*requested) == "" {
		return payload, nil
	}
	selected := wire.SelectedReasoning(payload, false)
	if selected.UpdatePath == "" || selected.Persistent() || selected.Effort == *requested {
		return payload, nil
	}
	return sjson.SetBytes(payload, selected.Path, *requested)
}
