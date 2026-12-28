package exchange

import (
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/transport"
	"github.com/TokenFlux/TokenRouter/internal/gateway/session"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// openai_encrypted_lineage.go records rejected encrypted-content digests and
// removes known rejected items from subsequent request payloads.
// Rejected encrypted reasoning can be replayed by later HTTP or WebSocket
// turns. Tracking stores ciphertext digests per provider under the session or API key, so
// subsequent requests can remove known rejected items while accepting different
// ciphertext. The HTTP bridge reuses the ingress session hash when one was
// bound upstream.
//
// Collection precedes removal because stripped input no longer contains the
// bytes needed to recognize the rejected items. The shared session store owns
// digest expiry and capacity; this adapter delegates storage and raw payload
// editing. Stripping errors return the supplied payload and zero removals,
// leaving error recovery to the request execution that requested the strip.

const (
	// OpenAIInvalidEncryptedContentReason identifies rejected encrypted
	// reasoning or compaction items. Clients may resend these items in
	// later turns, repeating the rejection and retry. The shared session
	// store keeps their digests with TTL and capacity limits. Later
	// requests strip matching digests; newly encrypted content has a
	// different digest.

	OpenAIInvalidEncryptedContentReason = "invalid_encrypted_content"

	// OpenAIWSIngressLineageContextKey carries the ingress session hash in
	// Gin context so HTTP bridge turns use the same key for invalid-content
	// tracking.
	OpenAIWSIngressLineageContextKey = "openai_ws_ingress_session_hash"
)

// OpenAIEncryptedLineage tracks rejected ciphertext in the session store shared
// by HTTP and WS.
type OpenAIEncryptedLineage struct {
	Store *session.OpenAIWSStateStore // shared HTTP/WS lineage state
	// TTL supplies the expiry used for newly recorded rejection digests.
	// Callers configure it whenever Store is present and Mark can record
	// input.
	TTL func() time.Duration
}

// lineageSessionKey scopes a session's rejections to one provider, because
// another provider may still be able to read the same ciphertext.
func lineageSessionKey(sessionHash string, providerID int64) string {
	if sessionHash = strings.TrimSpace(sessionHash); sessionHash == "" {
		return ""
	}
	return fmt.Sprintf("session:%d:%s", providerID, sessionHash)
}

// lineageKeyScope covers every session of the caller's API key on one provider.
func lineageKeyScope(c *gin.Context, providerID int64) string {
	if key := gatewayhttp.APIKeyIDFromContext(c); key > 0 {
		return fmt.Sprintf("key:%d:%d", key, providerID)
	}
	return ""
}

// Mark records rejected ciphertext digests. Digests the upstream identified are
// kept for all sessions of the API key on this provider, so parallel threads
// with the same history do not repeat the failure. Others stay in this session.
// Callers collect digests before removing their items and supply TTL when Store
// is configured. Missing store, blank scope, or empty digests skips recording.
func (s *OpenAIEncryptedLineage) Mark(c *gin.Context, groupID int64, sessionHash string, providerID int64, digests []string, identified bool) {
	if s == nil || s.Store == nil || len(digests) == 0 {
		return
	}
	scope := lineageSessionKey(sessionHash, providerID)
	if shared := lineageKeyScope(c, providerID); identified && shared != "" {
		scope = shared
	}
	if scope != "" {
		s.Store.MarkSessionInvalidEncryptedContent(groupID, scope, digests, s.TTL())
	}
}

// Digests returns the live rejected ciphertext digests of the session and of
// the caller's API key on this provider. A missing adapter or store, or a
// globally empty rejection tracker returns nil and avoids the lookups.
func (s *OpenAIEncryptedLineage) Digests(c *gin.Context, groupID int64, sessionHash string, providerID int64) map[string]struct{} {
	if s == nil || s.Store == nil || !s.Store.HasAnySessionInvalidEncryptedContent() {
		return nil
	}
	var digests map[string]struct{}
	for _, scope := range []string{lineageSessionKey(sessionHash, providerID), lineageKeyScope(c, providerID)} {
		if scope == "" {
			continue
		}
		found := s.Store.GetSessionInvalidEncryptedContentDigests(groupID, scope)
		if digests == nil {
			digests = found
			continue
		}
		maps.Copy(digests, found)
	}
	return digests
}

// SessionHash chooses the lineage key shared with an ingress WebSocket turn. It
// trims and prefers the bound ingress hash; otherwise GenerateOpenAISessionHash
// uses the HTTP session signals and the supplied request body.
func (s *OpenAIEncryptedLineage) SessionHash(c *gin.Context, body []byte) string {
	if c != nil {
		if fromCtx := strings.TrimSpace(c.GetString(OpenAIWSIngressLineageContextKey)); fromCtx != "" {
			return fromCtx
		}
	}
	return gatewayhttp.GenerateOpenAISessionHash(c, body)
}

// MarkPayload collects the ciphertext digests that message rejects, records
// them, and logs their count. The caller confirms the upstream rejection before invoking this
// helper. Payloads with no encrypted-content digests produce neither a stored
// entry nor this log.
func (s *OpenAIEncryptedLineage) MarkPayload(
	c *gin.Context,
	payload []byte,
	message string,
	logKey string,
	providerID int64,
	turn int,
) {
	digests, identified := openai.RejectedEncryptedDigests(payload, message)
	if len(digests) == 0 {
		return
	}
	s.Mark(c, OpenAIResponseGroupID(c), s.SessionHash(c, payload), providerID, digests, identified)
	transport.LogOpenAIWSModeInfo("%s provider_id=%d turn=%d digests=%d", logKey, providerID, turn, len(digests))
}

// Strip removes payload items whose ciphertext digests occur in invalid. It
// returns the resulting bytes and removal count, logging removals under logKey.
// A stripping error is logged under logKey plus _skip and returns the original
// payload with zero removals for the execution caller's recovery handling.
func (s *OpenAIEncryptedLineage) Strip(
	payload []byte,
	invalid map[string]struct{},
	logKey string,
	providerID int64,
	turn int,
) ([]byte, int) {
	strippedPayload, strippedCount, stripErr := openai.StripOpenAIInvalidEncryptedContentRaw(payload, invalid)
	if stripErr != nil {
		transport.LogOpenAIWSModeInfo(
			"%s_skip provider_id=%d turn=%d reason=strip_error cause=%s",
			logKey,
			providerID,
			turn, transport.TruncateOpenAIWSLogValue(stripErr.Error(), transport.OpenAIWSLogValueMaxLen),
		)
		// A failed raw edit leaves the supplied replay intact;
		// returning zero removals keeps callers from treating an
		// unmodified payload as repaired input.
		return payload, 0
	}
	if strippedCount > 0 {
		transport.LogOpenAIWSModeInfo(
			"%s provider_id=%d turn=%d stripped_items=%d",
			logKey,
			providerID,
			turn,
			strippedCount,
		)
	}
	return strippedPayload, strippedCount
}
