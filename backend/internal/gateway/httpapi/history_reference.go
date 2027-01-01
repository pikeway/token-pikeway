package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"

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
	if key.Group != nil && key.Group.RoutingPolicy.Enabled {
		caller.Shared = key.Group.RoutingPolicy.FeaturesConfig.SharedUpstreamResources()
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
	writeHistoryDenial(c, client, log, denial)
	return nil, false
}

// AuthorizeResources is AuthorizeHistory for entries that carry no stored
// conversation but may name upstream resources: native Gemini, images and video.
// A multipart form is checked as a whole and never changed.
func AuthorizeResources(c *gin.Context, owners *session.HistoryOwners, caller session.HistoryCaller, client protocol.ProtocolID, log *zap.Logger, body []byte) ([]byte, bool) {
	checked := body
	fields, multipart := formFields(c.GetHeader("Content-Type"), body)
	if multipart {
		checked = fields
	}
	forwarded, denial := owners.AuthorizeResources(c.Request.Context(), caller, checked)
	if denial != nil {
		writeHistoryDenial(c, client, log, denial)
		return nil, false
	}
	if multipart {
		return body, true
	}
	return forwarded, true
}

// writeHistoryDenial answers a rejected request in the format of its client.
func writeHistoryDenial(c *gin.Context, client protocol.ProtocolID, log *zap.Logger, denial *session.HistoryDenial) {
	log.Warn("gateway.history_reference_rejected", zap.String("reason", denial.Reason), zap.NamedError("lookup_error", denial.Cause))
	const kind = "invalid_request_error"
	switch {
	case denial.Thread:
		WriteThreadNotFound(c)
	case client == protocol.ProtocolAnthropicMessages:
		WriteAnthropicError(c, http.StatusBadRequest, kind, denial.Code, denial.Message)
	case client == protocol.ProtocolGeminiGenerateContent:
		WriteGoogleError(c, http.StatusBadRequest, denial.Message)
	default:
		DefaultOpenAIErrorOutput().WriteStreamingErrorWithCode(c, http.StatusBadRequest, kind, denial.Code, denial.Message, false, false)
	}
}

// formFields returns the text fields of a multipart form as a JSON object, and
// whether the body is such a form. A field like mask[file_id] is listed under its
// last part. Malformed forms list nothing; the entry has parsed them before.
func formFields(contentType string, body []byte) ([]byte, bool) {
	media, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.HasPrefix(media, "multipart/") {
		return nil, false
	}
	fields := make(map[string][]string)
	for reader := multipart.NewReader(bytes.NewReader(body), params["boundary"]); ; {
		part, err := reader.NextPart()
		if err != nil {
			break
		}
		if part.FileName() != "" {
			continue
		}
		value, err := io.ReadAll(part)
		if err != nil {
			break
		}
		names := strings.FieldsFunc(part.FormName(), func(c rune) bool { return c == '[' || c == ']' })
		if len(names) > 0 {
			name := names[len(names)-1]
			fields[name] = append(fields[name], string(value))
		}
	}
	listed, _ := json.Marshal(fields) // strings always encode
	return listed, true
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
	// Containers, files and audio outlive an answer that is not stored.
	extract := session.DeliveredResourceIDs
	both := func(other func([]byte) []string) func([]byte) []string {
		return func(event []byte) []string { return append(other(event), session.DeliveredResourceIDs(event)...) }
	}
	switch client {
	case protocol.ProtocolOpenAIResponses:
		if IsOpenAIResponsesCompactPath(c) {
			return func() {} // a compaction only repeats items of its request
		}
		// Without storage no item can be named.
		if gjson.GetBytes(body, "store").Type != gjson.False {
			extract = both(session.DeliveredItemIDs)
		}
	case protocol.ProtocolAnthropicMessages:
		if gjson.GetBytes(body, "thread").IsObject() {
			extract = both(session.DeliveredMessageID)
		}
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
