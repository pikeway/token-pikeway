package generatecontent

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
	"github.com/TokenFlux/TokenRouter/internal/upstream/antigravity"
)

var pikewaySessionHeaders = []string{
	"X-Claude-Code-Session-Id", "session-id", "session_id", "conversation_id",
	"X-Session-Affinity", "X-Session-Id", "X-OpenCode-Session", "X-Conversation-ID",
}

// pikeway_antigravity.go is a Pikeway addition: requests of the official
// Antigravity client go upstream as the client wrote them. The fixes for other
// clients (an identity prompt, rewritten tool schemas) only distort them.

// pikewayPatch applies patch unless the official client sent body.
func (a *geminiExecutionAdapter) pikewayPatch(body []byte, patch func([]byte) ([]byte, error)) ([]byte, error) {
	if clientmeta.AntigravityClientMismatch(a.c.GetHeader("User-Agent"), body) == "" {
		return body, nil
	}
	return patch(body)
}

// pikewayPrepared makes every dispatch of the attempt carry the client's own
// request id, when it sent one, a session id for its conversation, and a
// credential-scoped prompt_id when the attempt switched accounts.
func pikewayPrepared(p antigravityRetryLoopParams) func(*antigravity.RetryAdapter, antigravity.RetryInput) (*antigravity.RetryAdapter, antigravity.RetryInput) {
	fallback := uuid.NewString() // the same for every dispatch of this attempt
	return func(a *antigravity.RetryAdapter, in antigravity.RetryInput) (*antigravity.RetryAdapter, antigravity.RetryInput) {
		in.PrepareBody = func(body []byte) []byte {
			out := pikewayIdentify(body, p.provider.Record.ID, p.c.APIKeyID(), p.c.GetHeader, fallback)
			crossAccount := antigravityPromptIDCrossAccount(p.ctx, p.provider.Record.ID)
			mapped, err := antigravity.ApplyAntigravityPromptIDFailover(out, strconv.FormatInt(p.provider.Record.ID, 10), crossAccount)
			if err != nil {
				return out
			}
			return mapped
		}
		return a, in
	}
}

// pikewayIdentify sets requestId and request.sessionId of a v1internal body. The
// session is a signed int64 FNV-1a hash of account, API key and conversation, so
// customers never share one, signs span Hub's full int64 form, and no id of
// theirs is passed on that way.
func pikewayIdentify(body []byte, providerID, keyID int64, header func(string) string, fallback string) []byte {
	request := gjson.GetBytes(body, "request")
	if !request.IsObject() {
		return body
	}
	out := body
	if id := request.Get("labels.request_id").String(); id != "" {
		if set, err := sjson.SetBytes(out, "requestId", id); err == nil {
			out = set
		}
	}
	conversation := pikewayConversation(request, header)
	if conversation == "" {
		conversation = "random:" + fallback
	}
	seed := fmt.Appendf(nil, "pikeway-antigravity-session\x00%d\x00%d\x00%s", providerID, keyID, conversation)
	session := antigravity.HashAntigravitySessionID(seed)
	if set, err := sjson.SetBytes(out, "request.sessionId", session); err == nil {
		out = set
	}
	return out
}

// pikewayConversation is the best identity of the client's conversation:
// Antigravity's label or, in its API key mode, the id its system prompt states;
// a session header of another client; the first text.
func pikewayConversation(request gjson.Result, header func(string) string) string {
	if id := request.Get("labels.cascade_id").String(); id != "" {
		return "cascade:" + id
	}
	if id := clientmeta.AntigravityToldConversation(request); id != "" {
		return "cascade:" + id
	}
	for _, name := range pikewaySessionHeaders {
		if id := strings.TrimSpace(header(name)); id != "" {
			return "header:" + id
		}
	}
	first := ""
	request.Get("contents").ForEach(func(_, content gjson.Result) bool {
		if role := content.Get("role").String(); role == "user" || role == "" {
			content.Get("parts").ForEach(func(_, part gjson.Result) bool {
				first = part.Get("text").String()
				return first == ""
			})
		}
		return first == ""
	})
	if first == "" {
		return ""
	}
	return "text:" + first
}
