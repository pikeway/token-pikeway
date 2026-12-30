package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/modelcatalog"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing"
)

// models_list_test.go checks the encoded discovery limit against both arrays.

// TestModelListEncodedLimit crosses the limit with JSON escaping while the
// raw prompt alone still fits. The standard array must remain untouched.
func TestModelListEncodedLimit(t *testing.T) {
	for _, char := range []string{"x", "<"} {
		prompt := strings.Repeat(char, codexDiscoveryLimit/2)
		list := modelList{
			mode: automaticCodexCatalog, promptBytes: len(prompt),
			codex: []codexModel{{Slug: "coding", ModelMessages: codexModelMessages{Instructions: prompt}}},
		}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		list.write(c, []any{gin.H{"id": "coding"}})
		require.LessOrEqual(t, w.Body.Len(), codexDiscoveryLimit)
		require.Equal(t, "coding", gjson.GetBytes(w.Body.Bytes(), "data.0.id").String())
		require.Equal(t, char == "x", gjson.GetBytes(w.Body.Bytes(), "models").Exists())
	}
}

// TestLongContextNames lists [1m] names only for Claude models that serve
// Messages with a 1M context.
func TestLongContextNames(t *testing.T) {
	item := func(id string, context int, protocols ...protocol.ProtocolID) listedModel {
		return listedModel{id: id, target: &routing.RequestableModel{ID: id, Protocols: protocols}, attributes: modelcatalog.Attributes{Context: &context}}
	}
	messages := protocol.ProtocolAnthropicMessages
	list := &modelList{items: []listedModel{
		item("claude-opus-4-7", 1_000_000, messages),
		item("claude-haiku-4-5", 200_000, messages),
		item("claude-sonnet-4-6", 1_000_000, messages),
		item("claude-sonnet-4-6[1m]", 1_000_000, messages),
		item("claude-chat", 1_000_000, protocol.ProtocolOpenAIChatCompletions),
		item("gpt-5.5", 1_000_000, messages),
		{id: "claude-unknown", target: &routing.RequestableModel{ID: "claude-unknown", Protocols: []protocol.ProtocolID{messages}}},
	}}
	list.addLongContextModels()
	var ids []string
	for _, entry := range list.items {
		ids = append(ids, entry.id)
	}
	require.Equal(t, []string{"claude-opus-4-7", "claude-opus-4-7[1m]", "claude-haiku-4-5", "claude-sonnet-4-6", "claude-sonnet-4-6[1m]", "claude-chat", "gpt-5.5", "claude-unknown"}, ids)
}
