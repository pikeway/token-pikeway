package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/gateway/session"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry/logging"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/anthropic"
)

// history_reference.go applies the shared history check to HTTP requests and
// records what their answers hand out. Entries call it before moderation,
// funding and provider selection, so a rejected reference costs nothing and is
// never blamed on a provider.

// HistoryCaller identifies the owner of a request under its effective key.
func HistoryCaller(key *apikey.APIKey, userID int64) session.HistoryCaller {
	caller := session.HistoryCaller{UserID: userID, KeyID: key.ID}
	if key.GroupID != nil {
		caller.GroupID = *key.GroupID
	}
	return caller
}

// AuthorizeHistory returns the body to forward. When the request names history
// that the caller may not use, it writes the client error and returns false.
func AuthorizeHistory(c *gin.Context, owners *session.HistoryOwners, caller session.HistoryCaller, client protocol.ProtocolID, log *zap.Logger, body []byte) ([]byte, bool) {
	forwarded, denial := owners.Authorize(c.Request.Context(), caller, client, body)
	if denial == nil {
		return forwarded, true
	}
	log.Warn("gateway.history_reference_rejected", zap.String("reason", denial.Reason), zap.NamedError("lookup_error", denial.Cause))
	const kind = "invalid_request_error"
	switch {
	case denial.Thread:
		WriteThreadNotFound(c)
	case client == protocol.ProtocolAnthropicMessages:
		WriteAnthropicError(c, http.StatusBadRequest, kind, denial.Code, denial.Message)
	default:
		DefaultOpenAIErrorOutput().WriteStreamingErrorWithCode(c, http.StatusBadRequest, kind, denial.Code, denial.Message, false, false)
	}
	return nil, false
}

// ContinuesThread reports whether a Messages body continues a server-side
// thread. Such a body holds only the newest messages, so an upstream that cannot
// read the thread must not receive it.
func ContinuesThread(body []byte) bool {
	return len(anthropic.ThreadReferences(gjson.ParseBytes(body))) > 0
}

// WriteThreadNotFound tells a Messages client to resend its full conversation.
// An answer that has begun as an event stream ends with the same error object.
func WriteThreadNotFound(c *gin.Context) {
	if !CommittedSSE(c) {
		c.Data(http.StatusNotFound, "application/json; charset=utf-8", []byte(anthropic.ThreadNotFoundBody))
		return
	}
	MarkOpsStreamError(c, "not_found_error", "thread_not_found", http.StatusNotFound)
	EmitLocalTerminalSSE(c, []byte("event: error\ndata: "+anthropic.ThreadNotFoundBody+"\n\n"))
}

// RecordHistory watches the answer for identifiers that the client may send back
// and records their ownership. It does nothing for requests whose answer cannot
// be referenced later. The returned function must run before the handler returns.
func RecordHistory(c *gin.Context, owners *session.HistoryOwners, caller session.HistoryCaller, client protocol.ProtocolID, body []byte) func() {
	var extract func([]byte) []string
	switch client {
	case protocol.ProtocolOpenAIResponses:
		// A compaction only reuses items, and without storage nothing can be named.
		if !IsOpenAIResponsesCompactPath(c) && gjson.GetBytes(body, "store").Type != gjson.False {
			extract = session.DeliveredItemIDs
		}
	case protocol.ProtocolAnthropicMessages:
		if gjson.GetBytes(body, "thread").IsObject() {
			extract = session.DeliveredMessageID
		}
	}
	if extract == nil {
		return func() {}
	}
	ctx := c.Request.Context()
	return ObserveDeliveredHistory(c, session.NewHistoryScanner(extract, func(ids []string) {
		LogHistoryRecordFailure(owners.Record(ctx, caller, ids), caller)
	}))
}

// LogHistoryRecordFailure reports a failed ownership write. The answer is still
// delivered; the client has to send full items instead of references.
func LogHistoryRecordFailure(err error, caller session.HistoryCaller) {
	if err == nil {
		return
	}
	logging.L().Warn("gateway.history_record_failed", zap.Int64("group_id", caller.GroupID), zap.Int64("api_key_id", caller.KeyID), zap.Error(err))
}
