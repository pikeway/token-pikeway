package harness_regression

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	gatewayexchange "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi/exchange"
	modelshttp "github.com/TokenFlux/TokenRouter/internal/gateway/modeldisplay/httpapi"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/catalogue"
	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient"
	"github.com/TokenFlux/TokenRouter/internal/modelcatalog"
	catalogtest "github.com/TokenFlux/TokenRouter/internal/modelcatalog/testkit"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/provider/modelrules"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	upstreampkg "github.com/TokenFlux/TokenRouter/internal/upstream"
)

// harness_models_scenario_test.go covers gateway/modeldisplay/httpapi, including
// models_capabilities.go, and gateway/httpapi/exchange/openai_auxiliary_count.go
// (capabilities 13 and 15, bug 7). Lists read the embedded model catalog.

// catalogModels are the models offered to every test key.
var catalogModels = map[string]modelrules.Target{
	"claude-sonnet-4-5":         {Platform: "anthropic", ProviderType: "apikey", UpstreamProtocol: string(protocol.ProtocolAnthropicMessages)},
	"claude-haiku-4-5":          {Platform: "anthropic", ProviderType: "apikey", UpstreamProtocol: string(protocol.ProtocolAnthropicMessages)},
	"claude-opus-5-5":           {Platform: "anthropic", ProviderType: "apikey", UpstreamProtocol: string(protocol.ProtocolAnthropicMessages)},
	"claude-3-5-haiku-20241022": {Platform: "anthropic", ProviderType: "apikey", UpstreamProtocol: string(protocol.ProtocolAnthropicMessages)},
	"gpt-5.4":                   {Platform: "openai", ProviderType: "apikey", UpstreamProtocol: string(protocol.ProtocolOpenAIResponses)},
}

// fixedModels offers catalogModels on one client protocol.
type fixedModels struct{ client protocol.ProtocolID }

// countTransport answers count requests and records whether one was sent. The
// embedded nil interface makes any other use of the transport fail loudly.
type countTransport struct {
	httpclient.UpstreamTransport
	reply string
	sent  int
}

func (m fixedModels) models(names []string) routing.RequestableModelsResult {
	var out routing.RequestableModelsResult
	for _, name := range names {
		target, ok := catalogModels[name]
		if !ok {
			continue
		}
		target.Model, target.ClientProtocol = name, string(m.client)
		out.Models = append(out.Models, routing.RequestableModel{ID: name, Protocols: []protocol.ProtocolID{m.client}, Routes: []routing.RequestableRoute{{Target: target}}})
	}
	return out
}

func (m fixedModels) ResolveRequestableModels(context.Context, *int64, string) routing.RequestableModelsResult {
	names := make([]string, 0, len(catalogModels))
	for name := range catalogModels {
		names = append(names, name)
	}
	return m.models(names)
}

func (m fixedModels) ResolveSelectedModels(_ context.Context, _ *int64, _ string, names []string) routing.RequestableModelsResult {
	return m.models(names)
}

func (c *countTransport) Do(*http.Request, string, int64, int) (*http.Response, error) {
	c.sent++
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(c.reply))}, nil
}

// listModels calls the model list a client of proto reads.
func listModels(t *testing.T, client protocol.ProtocolID, path string) gjson.Result {
	t.Helper()
	groupID := int64(9)
	key := &apikey.APIKey{ID: 7, GroupID: &groupID, Group: &routing.Group{ID: groupID, AllowedProtocols: textProtocols}}
	platform := ""
	if client == messagesProtocol {
		platform = "anthropic"
	}
	attributes := &routing.ModelAttributeService{Catalog: routing.ModelAttributeCatalog{View: catalogtest.OfflineView}}
	handler := modelshttp.NewHandler(modelshttp.Sources{
		Catalogue:    fixedModels{client: client},
		ReadAccess:   func(*gin.Context) (*apikey.APIKey, bool) { return key, true },
		ReadPlatform: func(*gin.Context) (string, bool) { return platform, platform != "" },
	}, catalogue.ModelDisplayCatalogue{}, attributes)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, path, nil)
	if client == geminiProtocol {
		handler.GeminiV1BetaListModels(c)
	} else {
		handler.Models(c)
	}
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	return gjson.Parse(recorder.Body.String())
}

// TestModelDiscovery_CapabilitiesPerProtocol publishes limits and features in
// the list of every client family, under the names that family uses.
func TestModelDiscovery_CapabilitiesPerProtocol(t *testing.T) {
	for _, client := range []protocol.ProtocolID{messagesProtocol, responsesProtocol, chatProtocol} {
		t.Run(string(client), func(t *testing.T) {
			sonnet := listModels(t, client, "/v1/models").Get(`data.#(id=="claude-sonnet-4-5")`)
			require.EqualValues(t, 200_000, sonnet.Get("context_length").Int(), sonnet.Raw)
			require.EqualValues(t, 200_000, sonnet.Get("max_input_tokens").Int())
			require.EqualValues(t, 64_000, sonnet.Get("max_output_tokens").Int())
			require.True(t, sonnet.Get("tool_call").Bool())
			require.Contains(t, sonnet.Get("input_modalities").Raw, `"image"`)
			require.True(t, sonnet.Get("reasoning.supported").Bool())
			require.False(t, sonnet.Get("capabilities").Exists(), "Anthropic defines this object and requires every key in it")
		})
	}
	t.Run(string(geminiProtocol), func(t *testing.T) {
		sonnet := listModels(t, geminiProtocol, "/v1beta/models").Get(`models.#(name=="models/claude-sonnet-4-5")`)
		require.EqualValues(t, 200_000, sonnet.Get("inputTokenLimit").Int(), sonnet.Raw)
		require.EqualValues(t, 64_000, sonnet.Get("outputTokenLimit").Int())
		require.True(t, sonnet.Get("thinking").Bool())
	})
}

// TestModelDiscovery_ThinkingSupport states which thinking controls a model
// takes, since a client that guesses wrong gets a 400.
func TestModelDiscovery_ThinkingSupport(t *testing.T) {
	data := listModels(t, chatProtocol, "/v1/models")
	reasoning := func(id string) gjson.Result { return data.Get(`data.#(id=="` + id + `").reasoning`) }

	t.Run("budget model", func(t *testing.T) {
		require.True(t, reasoning("claude-sonnet-4-5").Get("supported").Bool())
		require.EqualValues(t, 1024, reasoning("claude-sonnet-4-5").Get("budget_tokens.min").Int())
	})
	t.Run("effort model", func(t *testing.T) {
		require.Contains(t, reasoning("claude-opus-5-5").Get("efforts").Raw, `"high"`)
		require.False(t, reasoning("claude-opus-5-5").Get("budget_tokens").Exists(), "this model rejects a budget")
		require.Contains(t, reasoning("gpt-5.4").Get("efforts").Raw, `"xhigh"`)
		require.True(t, reasoning("gpt-5.4").Get("can_disable").Bool(), "it accepts effort none")
	})
	t.Run("model without thinking", func(t *testing.T) {
		require.JSONEq(t, `{"supported":false}`, reasoning("claude-3-5-haiku-20241022").Raw)
	})
}

// TestModelDiscovery_ContextWindow reports catalog limits and leaves unknown
// ones out, because clients trim their history to this number.
func TestModelDiscovery_ContextWindow(t *testing.T) {
	data := listModels(t, chatProtocol, "/v1/models")
	view := catalogtest.OfflineView()
	for name, target := range catalogModels {
		t.Run(name, func(t *testing.T) {
			target.Model, target.ClientProtocol = name, string(chatProtocol)
			attributes := view.Resolve(target, modelcatalog.Attributes{}).Attributes
			published := data.Get(`data.#(id=="` + name + `").context_length`)
			require.Equal(t, attributes.Context != nil, published.Exists())
			if attributes.Context != nil {
				require.EqualValues(t, *attributes.Context, published.Int())
			}
		})
	}
	t.Run("known limit", func(t *testing.T) {
		require.EqualValues(t, 200_000, data.Get(`data.#(id=="claude-haiku-4-5").context_length`).Int())
	})
}

// TestModelDiscovery_CodexManifest covers bug 7: the Codex manifest gave these
// Claude models a 272K window, so Codex compacted too late and got a 400.
func TestModelDiscovery_CodexManifest(t *testing.T) {
	manifest := listModels(t, responsesProtocol, "/v1/models?format=codex")
	for _, model := range []string{"claude-sonnet-4-5", "claude-haiku-4-5"} {
		t.Run(model, func(t *testing.T) {
			entry := manifest.Get(`models.#(slug=="` + model + `")`)
			require.True(t, entry.Exists(), manifest.Raw)
			require.EqualValues(t, 200_000, entry.Get("context_window").Int())
			require.Contains(t, entry.Get("input_modalities").Raw, `"image"`)
		})
	}
	t.Run("same limit as the ordinary list", func(t *testing.T) {
		data := listModels(t, responsesProtocol, "/v1/models")
		for _, entry := range manifest.Get("models").Array() {
			id := entry.Get("slug").String()
			require.Equal(t, data.Get(`data.#(id=="`+id+`").max_input_tokens`).Int(), entry.Get("context_window").Int(), id)
		}
	})
}

// countTokens counts a Messages request on a provider of platform.
func countTokens(t *testing.T, platform string, transport *countTransport) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens", nil)
	counter := &gatewayexchange.TokenCounter{
		Requests: &gatewayexchange.OpenAIRequests{Credentials: &provider.OpenAIExecutionCredentials{}, Transport: transport},
		Output:   &gatewayexchange.OpenAIResponseOutput{Options: gatewayexchange.OpenAIResponseOptions{Configured: true, ReadLimit: 1 << 20}},
	}
	target := gatewayprovider.NewExecutionProvider(&provider.Record{ID: 1, Platform: platform, Type: "apikey", Credentials: map[string]any{"api_key": "test-key"}})
	body := []byte(`{"model":"gpt-5.4","messages":[{"role":"user","content":"hello world"}]}`)
	require.NoError(t, counter.ForwardCountTokensAsAnthropic(t.Context(), c, target, body, ""))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	return recorder
}

// TestTokenCount_EstimationMarker labels counts the gateway computed itself, so
// a client can tell an estimate from the upstream tokenizer.
func TestTokenCount_EstimationMarker(t *testing.T) {
	for _, platform := range []string{"grok", "kimi"} {
		t.Run(platform, func(t *testing.T) {
			transport := &countTransport{}
			recorder := countTokens(t, platform, transport)
			require.Positive(t, gjson.Get(recorder.Body.String(), "input_tokens").Int(), recorder.Body.String())
			require.Equal(t, upstreampkg.TokenCountEstimated, recorder.Header().Get(upstreampkg.TokenCountSourceHeader))
			require.Zero(t, transport.sent, "this platform has no counting endpoint")
		})
	}
}

// TestTokenCount_UpstreamPreferred returns the upstream's own number, unmarked,
// wherever the upstream can count.
func TestTokenCount_UpstreamPreferred(t *testing.T) {
	transport := &countTransport{reply: `{"object":"response.input_tokens","input_tokens":4321}`}
	recorder := countTokens(t, "openai", transport)
	t.Run("upstream number", func(t *testing.T) {
		require.JSONEq(t, `{"input_tokens":4321}`, recorder.Body.String())
		require.Equal(t, 1, transport.sent)
	})
	t.Run("no estimate marker", func(t *testing.T) {
		require.Empty(t, recorder.Header().Values(upstreampkg.TokenCountSourceHeader))
	})
}
