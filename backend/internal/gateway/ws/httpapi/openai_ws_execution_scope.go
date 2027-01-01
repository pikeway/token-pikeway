package httpapi

import (
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/clientmeta"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/gateway/session"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// openai_ws_execution_scope.go identifies one execution thread of a client.
// All agents of a Codex session send the same session ID, so replacing a
// connection or sharing its turn state by session would make a parent and its
// sub-agents cancel each other.

const codexWindowIDHeader = "x-codex-window-id" // "<thread>:<window number>"

// wsExecutionScope is empty when the client declares neither thread nor session.
type wsExecutionScope struct {
	hash   string // key-scoped hash of the declared conversation, and lane
	thread string // declared thread, for logs
	lane   string // concurrent request kind beside the user's turns, for logs
}

// resolveWSExecutionScope uses only identity the client declares. A hash of
// request content or a shared prompt cache key serves provider affinity but does
// not identify a conversation.
func resolveWSExecutionScope(c *gin.Context, body []byte, apiKeyID int64) wsExecutionScope {
	info := gatewayhttp.ExtractClientSession(c, body)
	id, ok := info.ForPurpose(session.StateAccess)
	if !ok {
		// The history check removes conversation hints from the frame, so use what
		// the entry read from the connection's opening frame.
		info = gatewayhttp.ClientSession(c)
		if id, ok = info.ForPurpose(session.StateAccess); !ok {
			return wsExecutionScope{}
		}
	}
	scope := wsExecutionScope{
		thread: info.Metadata[session.MetadataThreadID],
		lane:   wsExecutionLane(c, body, wsTurnMetadata(c, body)),
	}
	seed := fmt.Sprintf("openai_ws_exec:%d|%s", apiKeyID, id)
	if scope.lane != "" {
		seed += "|" + scope.lane
	}
	scope.hash = scheduler.DeriveSessionHash(seed)
	return scope
}

// wsExecutionLane separates requests that run beside the user's turns on the
// same thread, such as memory consolidation. Prewarming and compaction run in
// sequence with the turns and share their lane, as does an undeclared kind.
func wsExecutionLane(c *gin.Context, body []byte, metadata gjson.Result) string {
	switch kind := strings.ToLower(strings.TrimSpace(metadata.Get("request_kind").String())); kind {
	case "", "turn", "prewarm", "compaction":
	default:
		return "kind=" + kind
	}
	if strings.TrimSpace(metadata.Get("thread_id").String()) != "" {
		return ""
	}
	subagent := wsHeader(c, clientmeta.OpenAISubagentHeader)
	if subagent == "" {
		subagent = strings.TrimSpace(gjson.GetBytes(body, "client_metadata."+clientmeta.OpenAISubagentHeader).String())
	}
	if subagent == "" {
		return ""
	}
	return "subagent=" + strings.ToLower(subagent)
}

// wsTurnMetadata reads the handshake's turn metadata, or the copy in the frame.
func wsTurnMetadata(c *gin.Context, body []byte) gjson.Result {
	for _, raw := range []string{
		wsHeader(c, clientmeta.CodexTurnMetadataHeader),
		gjson.GetBytes(body, "client_metadata."+clientmeta.CodexTurnMetadataHeader).String(),
	} {
		if gjson.Valid(raw) {
			return gjson.Parse(raw)
		}
	}
	return gjson.Result{}
}

func wsHeader(c *gin.Context, name string) string {
	if c == nil || c.Request == nil {
		return ""
	}
	return strings.TrimSpace(c.GetHeader(name))
}
