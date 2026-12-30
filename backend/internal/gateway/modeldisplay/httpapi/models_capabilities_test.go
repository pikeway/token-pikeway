package httpapi

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/catalogue"
	"github.com/TokenFlux/TokenRouter/internal/modelcatalog"
	catalogtest "github.com/TokenFlux/TokenRouter/internal/modelcatalog/testkit"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing"
)

// models_capabilities_test.go checks the published limits against the built-in
// catalogue, because clients size their requests from them.

// TestModelListsPublishCapabilities checks limits and thinking support in every
// list shape, and that a model without known attributes gains no invented ones.
func TestModelListsPublishCapabilities(t *testing.T) {
	service := &routing.ModelAttributeService{Catalog: routing.ModelAttributeCatalog{View: catalogtest.OfflineView}}
	models := func(client protocol.ProtocolID) []routing.RequestableModel {
		var out []routing.RequestableModel
		for _, name := range []string{"claude-sonnet-4-5", "claude-3-5-haiku-20241022"} {
			out = append(out, routing.RequestableModel{ID: name, Protocols: []protocol.ProtocolID{client}, Routes: []routing.RequestableRoute{{Target: claudeTarget(name, client)}}})
		}
		return out
	}
	for _, forced := range []string{"", "anthropic"} {
		p := &modelsBackendStub{key: prefaceKey(), forced: forced, result: routing.RequestableModelsResult{Models: models(protocol.ProtocolAnthropicMessages)}}
		c, w := modelsContext()
		NewHandler(p.sources(), catalogue.ModelDisplayCatalogue{}, service).Models(c)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		sonnet := gjson.Get(w.Body.String(), `data.#(id=="claude-sonnet-4-5")`)
		for path, want := range map[string]int64{"context_length": 200_000, "max_input_tokens": 200_000, "max_output_tokens": 64_000, "max_tokens": 64_000} {
			require.Equal(t, want, sonnet.Get(path).Int(), path)
		}
		require.True(t, sonnet.Get("reasoning.supported").Bool())
		require.Equal(t, int64(1024), sonnet.Get("reasoning.budget_tokens.min").Int())
		require.Contains(t, sonnet.Get("input_modalities").Raw, "image")

		haiku := gjson.Get(w.Body.String(), `data.#(id=="claude-3-5-haiku-20241022")`)
		require.JSONEq(t, `{"supported":false}`, haiku.Get("reasoning").Raw)
		require.False(t, haiku.Get("context_length").Exists())
	}

	p := &modelsBackendStub{key: prefaceKey(), result: routing.RequestableModelsResult{Models: models(protocol.ProtocolGeminiGenerateContent)}}
	c, w := modelsContext()
	NewHandler(p.sources(), catalogue.ModelDisplayCatalogue{}, service).GeminiV1BetaListModels(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	sonnet := gjson.Get(w.Body.String(), "models.0")
	require.Equal(t, int64(200_000), sonnet.Get("inputTokenLimit").Int())
	require.Equal(t, int64(64_000), sonnet.Get("outputTokenLimit").Int())
	require.True(t, sonnet.Get("thinking").Bool())
}

// TestListReasoningNarrowedEfforts omits a catalogue default that an override
// removed, since a client that sends it would be rejected.
func TestListReasoningNarrowedEfforts(t *testing.T) {
	attrs := codingAttributes("coding")
	require.Equal(t, new("medium"), listReasoning(attrs).Default)

	attrs.ReasoningOptions = new([]modelcatalog.ReasoningOption{{Type: "effort", Values: []*string{new("none"), new("low")}}})
	reasoning := listReasoning(attrs)
	require.Equal(t, []string{"none", "low"}, reasoning.Efforts)
	require.Nil(t, reasoning.Default)
	require.True(t, reasoning.CanDisable)
	require.Nil(t, reasoning.BudgetTokens)
}
