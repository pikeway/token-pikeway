package httpapi

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	gatewaysession "github.com/TokenFlux/TokenRouter/internal/gateway/session"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/grok"
	protocolopenai "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// session_identity.go derives provider-affinity hashes from HTTP requests.
// Affinity can use explicit headers, a prompt cache key or selected request
// content. Bindings already stored under these hashes keep running sessions on
// their provider, so the formulas stay as they are; session_resolution.go
// describes the session for every other purpose. Selected or forced platform
// evidence determines whether Grok-specific conversation and model
// qualification participate.
//
// The scheduling hash uses one final seed. Explicit-only media callers skip content
// fallback and Grok model qualification, while ordinary text hashing can use
// both. Review-parent affinity binds separately to validated lineage, keeping a
// parent conversation signal distinct from per-turn request identifiers and
// unrelated client correlation metadata.

// These header names identify supported conversation signals for routing.
const (
	OpenCodeSessionAffinityHeader = "X-Session-Affinity"
	OpenCodeSessionIDHeader       = "X-Session-Id"
	OpenCodeNativeSessionHeader   = "X-OpenCode-Session"
	CodeBuddyConversationHeader   = "X-Conversation-ID"

	ClaudeCodeSessionHeader = "X-Claude-Code-Session-Id"
)

// explicitOpenAIHeaderSessionNames orders the affinity headers. Grok-specific
// header fallback is selected separately by request context.
var explicitOpenAIHeaderSessionNames = []string{
	"session-id",
	"session_id",
	"conversation_id",
	OpenCodeSessionAffinityHeader,
	OpenCodeSessionIDHeader,
	OpenCodeNativeSessionHeader,
	CodeBuddyConversationHeader,
}

// WithOpenAIGuardianParentAffinity binds the current session hash for an
// unambiguous Codex review parent. Nil context, missing Gin context or
// unrelated models retain the supplied context. A live request is required when
// lineage headers are read; validated header/body evidence supplies the parent
// seed.
func WithOpenAIGuardianParentAffinity(ctx context.Context, c *gin.Context, body []byte, model string) context.Context {
	if ctx == nil || c == nil || !clientmeta.IsCodexReviewModel(model) {
		return ctx
	}
	parent := clientmeta.CodexReviewParent(clientmeta.CodexReviewInput{Model: model, Body: body, Subagent: c.GetHeader(clientmeta.OpenAISubagentHeader), ParentThreadID: c.GetHeader(clientmeta.CodexParentThreadIDHeader), TurnMetadata: c.GetHeader(clientmeta.CodexTurnMetadataHeader)})
	if parent == "" {
		return ctx
	}
	current := scheduler.DeriveSessionHash(parent)
	if current == "" {
		return ctx
	}
	return requeststate.WithGuardianParentAffinity(ctx, requeststate.GuardianParentAffinity{CurrentSessionHash: current})
}

// ExplicitOpenAIHeaderSessionID returns the first nonblank trimmed supported
// session header in its configured order. Nil context returns empty; a nonnil
// context needs a request. Per-request correlation headers are excluded so
// changing turn IDs do not change this explicit affinity signal.
func ExplicitOpenAIHeaderSessionID(c *gin.Context) string {
	if c == nil {
		return ""
	}

	for _, header := range explicitOpenAIHeaderSessionNames {
		if sessionID := strings.TrimSpace(c.GetHeader(header)); sessionID != "" {
			return sessionID
		}
	}
	return ""
}

// ExplicitOpenAISessionID prefers supported session headers, then a prompt
// cache key from the OpenAI payload view. Nil context returns empty and other
// contexts need a request; the view supports a nested response.create envelope
// before reading its key.
func ExplicitOpenAISessionID(c *gin.Context, body []byte) string {
	if c == nil {
		return ""
	}

	sessionID := ExplicitOpenAIHeaderSessionID(c)
	if sessionID == "" && len(body) > 0 {
		// A nested response.create payload keeps its prompt cache key under response;
		// use the shared payload view before applying this header-free fallback.
		sessionID = strings.TrimSpace(protocolopenai.RequestPayloadView(body).Get("prompt_cache_key").String())
	}
	return sessionID
}

// ExplicitOpenAIRequestSessionID resolves supported headers before
// protocol-specific request signals. A nonnil context needs its request; nil
// returns empty. Grok context permits its conversation header after standard
// headers, then the root prompt cache key, then a recognized previous-response
// seed.
func ExplicitOpenAIRequestSessionID(c *gin.Context, body []byte) string {
	if c == nil {
		return ""
	}

	sessionID := ExplicitOpenAIHeaderSessionID(c)
	// After common session headers, permit the Grok conversation header only when
	// actual or forced platform evidence has not identified another execution
	// platform.
	if sessionID == "" && IsGrokRequestContext(c) {
		sessionID = strings.TrimSpace(c.GetHeader(grok.ConversationIDHeader))
	}
	if sessionID == "" && len(body) > 0 {
		sessionID = strings.TrimSpace(gjson.GetBytes(body, "prompt_cache_key").String())
	}
	// A recognized previous response can supply Grok affinity after explicit cache
	// input is absent; its labelled seed separates continuation from a literal
	// session header.
	if sessionID == "" && IsGrokRequestContext(c) && len(body) > 0 {
		sessionID = gatewaysession.GrokPreviousResponseSeed(body)
	}
	return sessionID
}

// GenerateExplicitOpenAISessionHash hashes the resolved explicit signal. Missing signals return empty,
// and content is not used as fallback. The explicit seed is not model-qualified
// by Grok affinity handling here.
func GenerateExplicitOpenAISessionHash(c *gin.Context, body []byte) string {
	sessionID := ExplicitOpenAIRequestSessionID(c, body)
	if sessionID == "" {
		return ""
	}

	return scheduler.DeriveSessionHash(sessionID)
}

// GenerateOpenAISessionHash derives routing affinity from explicit signals, the
// latest compaction item, or the shared content seed, in that order. Nil context
// or no usable seed returns empty; nonnil context requires its request.
//
// A compaction item replaces the history that content seeds are taken from, and
// only the account that produced it can read it, so it identifies the
// conversation better than whatever message now comes first. Content fallback
// rules belong to OpenAIAnchoredContentSeed, so only the content that helper selects can
// affect subsequent turn affinity.
func GenerateOpenAISessionHash(c *gin.Context, body []byte) string {
	if c == nil {
		return ""
	}

	sessionID := ExplicitOpenAIRequestSessionID(c, body)
	if sessionID == "" && len(body) > 0 {
		sessionID = gatewaysession.OpenAICompactionSeed(body)
	}
	// Without a declared identity, anchor on the opening of the conversation,
	// which later turns repeat. The anchor needs a user message: model, tools and
	// system prompt alone are the same for every conversation of an application.
	if sessionID == "" && len(body) > 0 {
		sessionID = gatewaysession.OpenAIAnchoredContentSeed(body)
	}
	return openAISessionHashFromSeed(sessionID, body, IsGrokRequestContext(c))
}

// RouteTextSession resolves the session of a Messages, Chat or Responses request
// and returns its affinity key with the prompt cache key the client declared.
// Responses requests keep that key in their body.
func RouteTextSession(c *gin.Context, source protocol.ProtocolID, model string, body []byte) (sessionHash, promptCacheKey string) {
	ResolveClientSession(c, body)
	sessionHash = GenerateOpenAISessionHash(c, body)
	if source != protocol.ProtocolOpenAIResponses {
		promptCacheKey = ExplicitOpenAIRequestSessionID(c, body)
	}
	if source == protocol.ProtocolAnthropicMessages {
		sessionHash, promptCacheKey = gatewaysession.MessagesMetadataSession(ClaudeCodeSessionIDFromHeader(c), sessionHash, promptCacheKey, model, body)
	}
	return routeOpenAISession(c, body, sessionHash), promptCacheKey
}

// RouteConnectionSession resolves the session of a WebSocket connection from its
// handshake and opening frame and returns its affinity key. fallbackSeed keys a
// connection without any other evidence.
func RouteConnectionSession(c *gin.Context, body []byte, fallbackSeed string) string {
	ResolveClientSession(c, body)
	return routeOpenAISession(c, body, GenerateOpenAISessionHashWithFallback(c, body, fallbackSeed))
}

// routeOpenAISession applies RouteClientSession to a compatible-protocol request
// whose body supplies the model that qualifies Grok affinity.
func routeOpenAISession(c *gin.Context, body []byte, key string) string {
	return RouteClientSession(c, key, func(id string) string {
		return openAISessionHashFromSeed(id, body, IsGrokRequestContext(c))
	})
}

// openAISessionHashFromSeed hashes a chosen seed. Grok affinity first qualifies
// it with the request model, keeping different model affinity from sharing one
// plain session seed. An empty seed returns empty.
func openAISessionHashFromSeed(seed string, body []byte, grokAffinity bool) string {
	if seed != "" && grokAffinity {
		seed = gatewaysession.GrokStickyAffinitySeed(seed, body)
	}
	return scheduler.DeriveSessionHash(seed)
}

// GenerateOpenAISessionHashWithFallback uses normal explicit/content resolution
// before a trimmed fallback seed. Blank fallback returns empty when normal
// resolution failed; a nonblank fallback can still produce a hash with nil Gin
// context.
func GenerateOpenAISessionHashWithFallback(c *gin.Context, body []byte, fallbackSeed string) string {
	sessionHash := GenerateOpenAISessionHash(c, body)
	if sessionHash != "" {
		return sessionHash
	}

	// Normal request evidence produced no affinity; derive the connection fallback
	// separately so an ingress identity remains available even with an empty
	// request body.
	seed := strings.TrimSpace(fallbackSeed)
	if seed == "" {
		return ""
	}

	return scheduler.DeriveSessionHash(seed)
}

// ClaudeCodeSessionIDFromHeader returns the sanitized Claude session signal for
// Messages routing. Missing context or request yields empty; shared validation
// rejects unusable correlation values.
func ClaudeCodeSessionIDFromHeader(c *gin.Context) string {
	if c == nil || c.Request == nil {
		return ""
	}
	return gatewaysession.SanitizeClientSessionID(c.GetHeader(ClaudeCodeSessionHeader))
}

// CodexClientSessionID returns the client's own Codex session header, before
// any outbound rewrite.
func CodexClientSessionID(c *gin.Context) string {
	if c == nil || c.Request == nil {
		return ""
	}
	if id := strings.TrimSpace(c.GetHeader("session-id")); id != "" {
		return id
	}
	return strings.TrimSpace(c.GetHeader("session_id"))
}

// IsGrokRequestContext resolves Grok classification from selected platform,
// then a nonblank forced platform, then its conversation header. Nil context
// returns false; a nonnil context needs a request when header fallback is
// reached. Selected labels other than the exact unknown sentinel take
// precedence over conflicting headers.
//
// Platform labels compare to grok as stored. The presence checks trim whitespace
// but do not normalize accepted labels, so producers supply canonical spelling;
// a nonblank padded or differently cased label suppresses header fallback and
// returns false here.
func IsGrokRequestContext(c *gin.Context) bool {
	if c == nil {
		return false
	}
	if platform := selectedOpsPlatform(c); platform != "" && platform != "unknown" {
		return platform == capability.PlatformGrok
	}
	if c.Request != nil {
		if platform, ok := apikey.ForcePlatformFromContext(c.Request.Context()); ok && strings.TrimSpace(platform) != "" {
			return platform == capability.PlatformGrok
		}
	}
	return strings.TrimSpace(c.GetHeader(grok.ConversationIDHeader)) != ""
}
