package httpapi

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewaycapture "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/identity/httpapi/authctx"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// session.go owns immutable request input, group state and the current provider attempt.

type textSession struct {
	repairs        *upstream.RepairBudget
	source         protocol.ProtocolID
	promptCacheKey string
	switchCount    int

	nativeClientDisconnect bool

	action            string
	cacheProviderID   int64 // only provider that holds the referenced context cache
	geminiConcurrency *gatewayhttp.ConcurrencyHelper
	acquireImage      func() bool

	signatureState        requeststate.GeminiSignatureState
	cleanNativeSignatures bool

	sessionAttempts *scheduler.SessionAttempts

	bindings     AttemptBindings
	c            *gin.Context
	apiKey       *apikey.APIKey
	subject      authctx.AuthSubject
	subscription *billing.UserSubscription
	reqLog       *zap.Logger

	body, forwardBody, sessionHashBody                                       []byte
	reqModel, forwardModel, sessionHash, previousResponseID, requestPlatform string

	reqStream, nativeCompactionV2, requireCompact bool
	grokAffinity                                  bool   // sessionHash was qualified for Grok
	directoryKey                                  string // affinity key of the Gemini CLI directory, or empty
	streamStarted                                 *bool

	responsesCodexClient, responsesImageIntent bool
	groupMapping                               routing.GroupMappingResult
	routingStart                               time.Time
	requiredCapability                         providercore.OpenAIEndpointCapability

	selection           *gatewaycapture.SelectionResult
	provider            *gatewaycapture.ExecutionProvider
	providerReleaseFunc func()

	result                  *execution.Observation
	writerSizeBeforeForward int
	cyberPolicyHandled      bool

	requestPayloadHash    string // cached HashUsageRequestPayload(body)
	hasRequestPayloadHash bool   // whether requestPayloadHash is populated

	passthroughFailoverState  openAIPassthroughFailoverState
	reportedFailureProviderID int64

	// filteredHosts is the startup trusted-host allowlist; filteredSource becomes
	// nonempty only while running the single alternate-host leg.
	filteredHosts      []string
	filteredSource     string
	filteredExcluded   map[int64]struct{}
	filteredSelections int

	// stickyProviderID is the session binding found when the request began, and
	// tentativeProviderIDs are the providers selection bound it to since then.
	stickyProviderID     int64
	tentativeProviderIDs []int64
}

func (b *textSession) Context() context.Context { return b.c.Request.Context() }

// CanAttempt reports whether the HTTP request remains available for provider
// replay. It delegates cancellation/disconnection checks to
// requestAllowsReplay. The separate RetryReady operation owns
// output-size permission after a forwarding failure.
func (b *textSession) CanAttempt() bool {
	return requestAllowsReplay(b.c)
}

func (b *textSession) payloadHash() string {
	if !b.hasRequestPayloadHash {
		b.requestPayloadHash = billing.HashUsageRequestPayload(b.body)
		b.hasRequestPayloadHash = true
	}
	return b.requestPayloadHash
}

func (b *textSession) prepareForwardBody(admitted []byte) {
	b.forwardBody = admitted
	if b.source != protocol.ProtocolGeminiGenerateContent && b.groupMapping.Mapped && b.bindings.Forward.ReplaceModelInBody != nil {
		b.forwardBody = b.bindings.Forward.ReplaceModelInBody(admitted, b.groupMapping.MappedModel)
	}
}
