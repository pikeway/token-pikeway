package anthropic

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// pikeway_chat_metadata.go derives API-key-scoped conversation metadata from
// explicit client session headers, preserving existing identities and raw privacy.

func ApplyPikewayChatMetadata(headers http.Header, keyID int64, body []byte) []byte {
	if keyID <= 0 || headers.Get("X-Claude-Code-Session-Id") != "" || gjson.GetBytes(body, "metadata.user_id").Exists() || !strings.HasPrefix(strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "model").String())), "claude-") {
		return body
	}
	var conversation string
	for _, name := range []string{"session-id", "session_id", "conversation_id", "X-Session-Affinity", "X-Session-ID", "X-OpenCode-Session", "X-OpenCode-Session-ID", "X-Conversation-ID"} {
		if conversation = strings.TrimSpace(headers.Get(name)); conversation != "" {
			break
		}
	}
	if conversation == "" {
		return body
	}
	scope := fmt.Sprintf("pikeway-anthropic-chat:%d", keyID)
	device := fmt.Sprintf("%x", sha256.Sum256([]byte(scope)))
	session := upstream.GenerateSessionUUID(scope + ":" + conversation)
	metadata := FormatMetadataUserID(device, "", session, NewMetadataFormatMinVersion)
	updated, err := sjson.SetBytes(body, "metadata.user_id", metadata)
	if err != nil {
		return body
	}
	return updated
}
