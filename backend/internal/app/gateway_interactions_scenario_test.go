package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/billing/pricing"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

const (
	interactionsPath = "/v1beta/interactions"

	interactionsReply = `{"id":"v1_a","object":"interaction","status":"requires_action","model":"gemini-2.5-pro","created":"2026-12-31T10:00:00Z",
		"steps":[{"type":"thought","signature":"SIG"},{"type":"function_call","id":"c1","name":"lookup","arguments":{"q":"a"}}],
		"usage":{"total_tokens":150,"total_input_tokens":100,"total_cached_tokens":40,"total_output_tokens":20,"total_thought_tokens":30}}`

	interactionsCreated = "event: interaction.created\n" +
		`data: {"event_type":"interaction.created","interaction":{"id":"v1_a","object":"interaction","status":"in_progress","model":"gemini-2.5-pro"}}` + "\n\n"
	interactionsText = `data: {"event_type":"step.start","index":0,"step":{"type":"model_output"}}` + "\n\n" +
		`data: {"event_type":"step.delta","index":0,"delta":{"type":"text","text":"hello"}}` + "\n\n"
	interactionsDone = `data: {"event_type":"step.stop","index":0}` + "\n\n" +
		`data: {"event_type":"interaction.completed","interaction":{"id":"v1_a","status":"completed","usage":{"total_tokens":150,"total_input_tokens":100,"total_cached_tokens":40,"total_output_tokens":20,"total_thought_tokens":30}}}` + "\n\ndata: [DONE]\n\n"
	interactionsFailed = `data: {"event_type":"error","error":{"code":"service_unavailable","message":"busy"}}` + "\n\n"
)

// interactionsUpstream records requests and answers with one fixed reply.
type interactionsUpstream struct {
	status int
	reply  string

	mu     sync.Mutex
	paths  []string
	keys   []string
	bodies []string
}

func (u *interactionsUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	u.paths = append(u.paths, r.URL.String())
	u.keys = append(u.keys, r.Header.Get("x-goog-api-key"))
	u.bodies = append(u.bodies, string(body))
	u.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if strings.Contains(u.reply, "data: ") {
		w.Header().Set("Content-Type", "text/event-stream")
	}
	if u.status != 0 {
		w.WriteHeader(u.status)
	}
	_, _ = io.WriteString(w, u.reply)
}

func (u *interactionsUpstream) seen() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.bodies...)
}

// interactionsLab starts a gateway whose providers use the given upstreams.
func interactionsLab(t *testing.T, change func(*labOptions), upstreams ...*interactionsUpstream) (*protocolLabRouter, func(method, path, body string) (int, string)) {
	t.Helper()
	options := labOptions{AllowedProtocols: []protocol.ProtocolID{protocol.ProtocolGeminiInteractions}}
	for i, upstream := range upstreams {
		server := httptest.NewServer(upstream)
		t.Cleanup(server.Close)
		spec := makeLabProviderSpec(int64(101+i), i, server.URL, findLabProviderKind("gemini"))
		spec.EnabledProtocols = []protocol.ProtocolID{protocol.ProtocolGeminiGenerateContent, protocol.ProtocolGeminiInteractions}
		options.Providers = append(options.Providers, spec)
	}
	if change != nil {
		change(&options)
	}
	lab := newProtocolLabRouter(t, options)
	gateway := httptest.NewServer(lab)
	t.Cleanup(gateway.Close)
	return lab, func(method, path, body string) (int, string) {
		request, err := http.NewRequestWithContext(t.Context(), method, gateway.URL+path, strings.NewReader(body))
		require.NoError(t, err)
		request.Header.Set("x-goog-api-key", "lab-api-key")
		response, err := gateway.Client().Do(request)
		require.NoError(t, err)
		defer func() { _ = response.Body.Close() }()
		reply, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		return response.StatusCode, string(reply)
	}
}

// requireInteractionsCharge checks the tokens and the price of the only request.
func requireInteractionsCharge(t *testing.T, lab *protocolLabRouter) {
	t.Helper()
	logs := lab.UsageLogs()
	require.Len(t, logs, 1)
	log := logs[0]
	require.Equal(t, []int{60, 40, 50}, []int{log.InputTokens, log.CacheReadTokens, log.OutputTokens})
	require.InDelta(t, 60e-6+40*0.1e-6+50*2e-6, log.TotalCost, 1e-12)
	require.Equal(t, interactionsPath, *log.InboundEndpoint)
	require.Equal(t, interactionsPath, *log.UpstreamEndpoint)
}

func interactionsPrices(options *labOptions) {
	options.Pricing = map[string]*pricing.ModelPricing{"gemini-2.5-pro": {InputPricePerToken: 1e-6, OutputPricePerToken: 2e-6, CacheReadPricePerToken: 0.1e-6}}
}

// TestInteractionsBuffered sends a tool turn with replayed steps. The provider
// must receive the same steps, the mapped model, and an explicit store=false.
func TestInteractionsBuffered(t *testing.T) {
	upstream := &interactionsUpstream{reply: interactionsReply}
	lab, call := interactionsLab(t, interactionsPrices, upstream)
	status, body := call(http.MethodPost, interactionsPath, `{"model":"gpt-5","system_instruction":"be brief","input":[
		{"type":"user_input","content":[{"type":"text","text":"find a"}]},
		{"type":"thought","signature":"OLD"},
		{"type":"function_call","id":"c0","name":"lookup","arguments":{"q":"b"},"signature":"CALL"},
		{"type":"function_result","call_id":"c0","name":"lookup","result":{"found":false}}],
		"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"q":{"type":"string"}}}}],
		"generation_config":{"thinking_level":"low","max_output_tokens":200}}`)
	require.Equal(t, http.StatusOK, status, body)
	require.Equal(t, "gpt-5", gjson.Get(body, "model").String())
	require.Equal(t, "requires_action", gjson.Get(body, "status").String())
	require.JSONEq(t, `[{"type":"thought","signature":"SIG"},{"type":"function_call","id":"c1","name":"lookup","arguments":{"q":"a"}}]`, gjson.Get(body, "steps").Raw)
	require.EqualValues(t, 150, gjson.Get(body, "usage.total_tokens").Int())

	require.Equal(t, []string{interactionsPath}, upstream.paths)
	require.NotEmpty(t, upstream.keys[0])
	require.JSONEq(t, `{"model":"gemini-2.5-pro","system_instruction":"be brief","store":false,"cache_control":{"mode":"off"},"input":[
		{"type":"user_input","content":[{"type":"text","text":"find a"}]},
		{"type":"thought","signature":"OLD"},
		{"type":"function_call","id":"c0","name":"lookup","arguments":{"q":"b"},"signature":"CALL"},
		{"type":"function_result","call_id":"c0","name":"lookup","result":{"found":false}}],
		"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"q":{"type":"string"}}}}],
		"generation_config":{"thinking_level":"low","max_output_tokens":200}}`, upstream.seen()[0])
	requireInteractionsCharge(t, lab)
	require.Equal(t, "low", *lab.UsageLogs()[0].ReasoningEffort)
}

// TestInteractionsStream checks the event order, the final usage and the charge.
func TestInteractionsStream(t *testing.T) {
	upstream := &interactionsUpstream{reply: interactionsCreated + interactionsText + interactionsDone}
	lab, call := interactionsLab(t, interactionsPrices, upstream)
	status, body := call(http.MethodPost, interactionsPath, `{"model":"gemini-2.5-pro","input":"hi","stream":true,"store":false}`)
	require.Equal(t, http.StatusOK, status, body)
	frames, err := readAllSSEFrames([]byte(body))
	require.NoError(t, err)
	var events []string
	for _, frame := range frames {
		events = append(events, frame.Event)
	}
	require.Equal(t, []string{"interaction.created", "interaction.status_update", "step.start", "step.delta", "step.stop", "interaction.completed", "done"}, events)
	require.EqualValues(t, 150, gjson.GetBytes(frames[5].Data, "interaction.usage.total_tokens").Int())
	require.True(t, gjson.Get(upstream.seen()[0], "stream").Bool())
	requireInteractionsCharge(t, lab)
}

// TestInteractionsRefusals checks that requests outside the subset cost nothing
// and never reach a provider.
func TestInteractionsRefusals(t *testing.T) {
	upstream := &interactionsUpstream{reply: interactionsReply}
	lab, call := interactionsLab(t, nil, upstream)
	for name, body := range map[string]string{
		"not JSON":            `{`,
		"no model":            `{"input":"hi"}`,
		"store":               `{"model":"gemini-2.5-pro","input":"hi","store":true}`,
		"background":          `{"model":"gemini-2.5-pro","input":"hi","background":true}`,
		"previous":            `{"model":"gemini-2.5-pro","input":"hi","previous_interaction_id":"v1_a"}`,
		"agent":               `{"agent":"deep-research","input":"hi"}`,
		"server tool":         `{"model":"gemini-2.5-pro","input":"hi","tools":[{"type":"google_search"}]}`,
		"audio output":        `{"model":"gemini-2.5-pro","input":"hi","response_format":{"type":"audio"}}`,
		"SVG output":          `{"model":"gemini-2.5-pro","input":"hi","response_format":{"type":"text","mime_type":"image/svg+xml"}}`,
		"response modalities": `{"model":"gemini-2.5-pro","input":"hi","response_modalities":["audio"]}`,
		"image URI":           `{"model":"gemini-2.5-pro","input":[{"type":"image","uri":"https://example.com/a.png"}]}`,
		"priority tier":       `{"model":"gemini-2.5-pro","input":"hi","service_tier":"priority"}`,
		"webhook":             `{"model":"gemini-2.5-pro","input":"hi","webhook_config":{"uris":["https://example.com"]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			status, reply := call(http.MethodPost, interactionsPath, body)
			require.Equal(t, http.StatusBadRequest, status, reply)
			require.Equal(t, "invalid_request", gjson.Get(reply, "error.code").String(), reply)
			require.NotEmpty(t, gjson.Get(reply, "error.message").String())
		})
	}
	for method, path := range map[string]string{
		http.MethodGet: interactionsPath + "/v1_a", http.MethodDelete: interactionsPath + "/v1_a", http.MethodPost: interactionsPath + "/v1_a/cancel",
	} {
		status, reply := call(method, path, "")
		require.Equal(t, http.StatusNotFound, status, reply)
		require.Equal(t, "not_found", gjson.Get(reply, "error.code").String(), reply)
	}
	require.Empty(t, upstream.seen())
	require.Empty(t, lab.UsageLogs())
	require.False(t, stage5ProviderWasPenalized(lab, 101))
}

// TestInteractionsImage checks that an image request reaches an image model with
// its images and settings, and is charged by what the provider reported.
func TestInteractionsImage(t *testing.T) {
	const (
		model   = "gemini-3-pro-image"
		usage   = `"usage":{"total_tokens":1230,"total_input_tokens":100,"total_output_tokens":1120,"output_tokens_by_modality":[{"modality":"image","tokens":1120}],"total_thought_tokens":10}`
		content = `[{"type":"image","data":"PHN2Zz48L3N2Zz4=","mime_type":"image/svg+xml"},{"type":"image","data":"AA==","mime_type":"image/png"}]`
	)
	prices := func(options *labOptions) {
		options.Pricing = map[string]*pricing.ModelPricing{model: {InputPricePerToken: 1e-6, OutputPricePerToken: 2e-6, ImageOutputPricePerToken: 30e-6}}
		options.Providers[0].Models, options.Providers[0].ModelMapping = []string{model}, nil
	}
	for name, test := range map[string]struct{ stream, reply string }{
		"buffered": {"false", `{"id":"v1_a","status":"completed","steps":[{"type":"model_output","content":` + content + `}],` + usage + `}`},
		"stream": {"true", interactionsCreated +
			`data: {"event_type":"step.start","index":0,"step":{"type":"model_output"}}` + "\n\n" +
			`data: {"event_type":"step.delta","index":0,"delta":{"type":"image","data":"PHN2Zz48L3N2Zz4=","mime_type":"image/svg+xml"}}` + "\n\n" +
			`data: {"event_type":"step.delta","index":0,"delta":{"type":"image","data":"AA==","mime_type":"image/png"}}` + "\n\n" +
			`data: {"event_type":"step.stop","index":0}` + "\n\n" +
			`data: {"event_type":"interaction.completed","interaction":{"id":"v1_a","status":"completed",` + usage + `}}` + "\n\ndata: [DONE]\n\n"},
	} {
		t.Run(name, func(t *testing.T) {
			upstream := &interactionsUpstream{reply: test.reply}
			lab, call := interactionsLab(t, prices, upstream)
			request := `{"model":"` + model + `","input":[{"type":"user_input","content":[{"type":"image","data":"BB==","mime_type":"image/png"},{"type":"text","text":"layers"}]}],
				"response_format":{"type":"image","image_size":"4K"},"generation_config":{"image_config":{"task":"svg_layering"}}`
			status, body := call(http.MethodPost, interactionsPath, request+`,"stream":`+test.stream+`}`)
			require.Equal(t, http.StatusOK, status, body)
			require.Contains(t, body, "PHN2Zz48L3N2Zz4=")
			require.Contains(t, body, `"data":"AA=="`)

			want := request + `,"store":false,"cache_control":{"mode":"off"}`
			if test.stream == "true" {
				want += `,"stream":true`
			}
			require.JSONEq(t, want+`}`, upstream.seen()[0])

			logs := lab.UsageLogs()
			require.Len(t, logs, 1)
			require.Equal(t, 1, logs[0].ImageCount, "the drawing and its preview are one image")
			require.Equal(t, "4K", *logs[0].ImageSize)
			require.InDelta(t, 100e-6+10*2e-6+1120*30e-6, logs[0].TotalCost, 1e-12)
		})
	}
}

// TestInteractionsTargets checks that only text and image models of AI Studio API key
// providers are used, and only by groups that enabled the protocol.
func TestInteractionsTargets(t *testing.T) {
	const request = `{"model":"gemini-2.5-pro","input":"hi"}`
	for name, test := range map[string]struct {
		change func(*labOptions)
		body   string
		status int
	}{
		"group without permission": {func(o *labOptions) { o.AllowedProtocols = nil }, request, http.StatusForbidden},
		"provider without protocol": {func(o *labOptions) {
			o.Providers[0].EnabledProtocols = []protocol.ProtocolID{protocol.ProtocolGeminiGenerateContent}
		}, request, http.StatusNotFound},
		"Code Assist account": {func(o *labOptions) {
			o.Providers[0].Type, o.Providers[0].EnabledProtocols = capability.ProviderTypeOAuth, nil
		}, request, http.StatusNotFound},
		"Vertex account": {func(o *labOptions) {
			o.Providers[0].Type, o.Providers[0].EnabledProtocols = capability.ProviderTypeServiceAccount, nil
		}, request, http.StatusNotFound},
		"speech model": {func(o *labOptions) {
			o.Providers[0].Models, o.Providers[0].ModelMapping = []string{"gemini-9-pro-tts"}, nil
		}, `{"model":"gemini-9-pro-tts","input":"hi"}`, http.StatusBadRequest},
		"image from a text model": {nil, `{"model":"gemini-2.5-pro","input":"hi","response_format":{"type":"image"}}`, http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			upstream := &interactionsUpstream{reply: interactionsReply}
			lab, call := interactionsLab(t, test.change, upstream)
			status, reply := call(http.MethodPost, interactionsPath, test.body)
			require.Equal(t, test.status, status, reply)
			require.Equal(t, gjson.String, gjson.Get(reply, "error.code").Type, reply)
			require.Empty(t, upstream.seen())
			require.Empty(t, lab.UsageLogs())
			require.False(t, stage5ProviderWasPenalized(lab, 101))
		})
	}
}

// TestInteractionsFailover checks that a provider that fails before any output is
// replaced, and that only the successful attempt is charged.
func TestInteractionsFailover(t *testing.T) {
	good := interactionsCreated + interactionsText + interactionsDone
	for name, first := range map[string]*interactionsUpstream{
		"HTTP error":   {status: http.StatusUnauthorized, reply: `{"error":{"code":"authentication","message":"bad key"}}`},
		"stream error": {reply: interactionsCreated + interactionsFailed},
	} {
		t.Run(name, func(t *testing.T) {
			second := &interactionsUpstream{reply: good}
			lab, call := interactionsLab(t, interactionsPrices, first, second)
			status, body := call(http.MethodPost, interactionsPath, `{"model":"gemini-2.5-pro","input":"hi","stream":true}`)
			require.Equal(t, http.StatusOK, status, body)
			require.Contains(t, body, "hello")
			require.Equal(t, 1, strings.Count(body, "interaction.created\n"), body)
			require.NotContains(t, body, "event: error")
			require.NotEmpty(t, first.seen())
			require.Len(t, second.seen(), 1)
			requireInteractionsCharge(t, lab)
		})
	}
}

// TestInteractionsUpstreamErrors checks the client's view when no provider is left.
func TestInteractionsUpstreamErrors(t *testing.T) {
	t.Run("refused request", func(t *testing.T) {
		lab, call := interactionsLab(t, nil, &interactionsUpstream{status: http.StatusBadRequest, reply: `{"error":{"code":"invalid_request","message":"tool schema is invalid"}}`})
		status, body := call(http.MethodPost, interactionsPath, `{"model":"gemini-2.5-pro","input":"hi"}`)
		require.Equal(t, http.StatusBadRequest, status, body)
		require.Equal(t, "invalid_request", gjson.Get(body, "error.code").String(), body)
		require.Empty(t, lab.UsageLogs())
		require.False(t, stage5ProviderWasPenalized(lab, 101))
	})
	t.Run("failed interaction", func(t *testing.T) {
		_, call := interactionsLab(t, nil, &interactionsUpstream{reply: `{"id":"v1_a","status":"failed","error":{"code":"api_error","message":"broken"}}`})
		status, body := call(http.MethodPost, interactionsPath, `{"model":"gemini-2.5-pro","input":"hi"}`)
		require.GreaterOrEqual(t, status, 500, body)
		require.Equal(t, gjson.String, gjson.Get(body, "error.code").Type, body)
	})
	t.Run("failure after output", func(t *testing.T) {
		_, call := interactionsLab(t, nil, &interactionsUpstream{reply: interactionsCreated + interactionsText + interactionsFailed})
		status, body := call(http.MethodPost, interactionsPath, `{"model":"gemini-2.5-pro","input":"hi","stream":true}`)
		require.Equal(t, http.StatusOK, status)
		frames, err := readAllSSEFrames([]byte(body))
		require.NoError(t, err)
		last := frames[len(frames)-1]
		require.Equal(t, "error", last.Event, body)
		require.Equal(t, "error", gjson.GetBytes(last.Data, "event_type").String())
		require.Equal(t, 1, strings.Count(body, "event: error"), body)
		require.NotContains(t, body, "interaction.completed")
	})
}
