package interactions

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// TestRequestRoundTrip converts every accepted field to IR and back. Only the
// storage and cache settings may differ from what the client sent.
func TestRequestRoundTrip(t *testing.T) {
	body := `{
		"model":"gemini-4-pro","stream":true,"store":false,"background":false,"service_tier":"standard",
		"cache_control":"off","prompt_cache_key":"chat-7","environment":null,
		"system_instruction":"Be brief.",
		"safety_settings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_NONE"}],
		"tools":[{"type":"function","name":"lookup","description":"Find","parameters":{"type":"object","properties":{"n":{"type":"number","maximum":12345678901234567890}}},"short_description":"f","defer_loading":false}],
		"generation_config":{"temperature":0.5,"top_p":0.9,"seed":7,"max_output_tokens":100,"stop_sequences":["END"],
			"tool_choice":{"allowed_tools":{"mode":"validated","tools":["lookup"]}},
			"stream_function_call_arguments":true,"thinking_level":"low","thinking_summaries":"auto"},
		"response_format":[{"type":"text","mime_type":"application/json","schema":{"type":"object"}}],
		"input":[
			{"type":"user_input","content":[{"type":"text","text":"one"},{"type":"text","text":"two"}]},
			{"type":"thought","signature":"SIG_THOUGHT","summary":[{"type":"text","text":"why"}]},
			{"type":"thought","signature":"SIG_ONLY"},
			{"type":"function_call","id":"c1","name":"lookup","arguments":{"n":12345678901234567890},"signature":"SIG_CALL"},
			{"type":"function_call","id":"c2","name":"lookup","arguments":{}},
			{"type":"function_result","call_id":"c1","name":"lookup","result":{"rows":[1.50]}},
			{"type":"function_result","call_id":"c2","is_error":true,"result":"denied"},
			{"type":"system_input","content":[{"type":"text","text":"now answer"}]},
			{"type":"model_output","content":[{"type":"text","text":"done","annotations":[{"type":"url_citation","url":"https://example.com"}]}]},
			{"type":"user_input","content":[{"type":"text","text":"thanks"}]}
		]}`
	req, err := DecodeRequest([]byte(body))
	require.NoError(t, err)
	require.False(t, *req.Store)
	require.Equal(t, ir.ToolRef{Kind: ir.ToolFunction, Name: "lookup"}, req.Messages[6].Parts[0].Result.Tool, "results name the function they answer")

	out, losses, err := EncodeRequest(req, ir.Dialect{})
	require.NoError(t, err)
	require.Empty(t, losses)
	require.JSONEq(t, `{
		"model":"gemini-4-pro","stream":true,"store":false,"cache_control":{"mode":"off"},"prompt_cache_key":"chat-7",
		"system_instruction":"Be brief.",
		"safety_settings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_NONE"}],
		"tools":[{"type":"function","name":"lookup","description":"Find","parameters":{"type":"object","properties":{"n":{"type":"number","maximum":12345678901234567890}}},"short_description":"f"}],
		"generation_config":{"temperature":0.5,"top_p":0.9,"seed":7,"max_output_tokens":100,"stop_sequences":["END"],
			"tool_choice":{"allowed_tools":{"mode":"validated","tools":["lookup"]}},
			"stream_function_call_arguments":true,"thinking_level":"low","thinking_summaries":"auto"},
		"response_format":{"type":"text","mime_type":"application/json","schema":{"type":"object"}},
		"input":[
			{"type":"user_input","content":[{"type":"text","text":"one"},{"type":"text","text":"two"}]},
			{"type":"thought","signature":"SIG_THOUGHT","summary":[{"type":"text","text":"why"}]},
			{"type":"thought","signature":"SIG_ONLY"},
			{"type":"function_call","id":"c1","name":"lookup","arguments":{"n":12345678901234567890},"signature":"SIG_CALL"},
			{"type":"function_call","id":"c2","name":"lookup","arguments":{}},
			{"type":"function_result","call_id":"c1","name":"lookup","result":{"rows":[1.50]}},
			{"type":"function_result","call_id":"c2","name":"lookup","is_error":true,"result":[{"type":"text","text":"denied"}]},
			{"type":"system_input","content":[{"type":"text","text":"now answer"}]},
			{"type":"model_output","content":[{"type":"text","text":"done","annotations":[{"type":"url_citation","url":"https://example.com"}]}]},
			{"type":"user_input","content":[{"type":"text","text":"thanks"}]}
		]}`, string(out))
	require.Contains(t, string(out), "12345678901234567890", "large numbers keep their digits")
}

// TestImageRequestRoundTrip sends back a conversation with images, as a client has
// to do because nothing is stored. Routing and pricing read the summary in IR.
func TestImageRequestRoundTrip(t *testing.T) {
	body := `{"model":"nano-banana-3","store":false,"cache_control":{"mode":"off"},
		"response_format":[{"type":"text","mime_type":"text/plain"},{"type":"image","mime_type":"image/png","aspect_ratio":"16:9","image_size":"8K","background":"transparent"}],
		"generation_config":{"image_config":{"task":"svg_layering"}},
		"input":[
			{"type":"user_input","content":[{"type":"text","text":"draw"}]},
			{"type":"thought","signature":"SIG","summary":[{"type":"text","text":"draft"},{"type":"image","data":"AA==","mime_type":"image/png"}]},
			{"type":"model_output","content":[{"type":"text","text":"here"},{"type":"image","data":"BB==","mime_type":"image/svg+xml"},{"type":"image","data":"CC==","mime_type":"image/png"}]},
			{"type":"user_input","content":[
				{"type":"image","data":"DD==","mime_type":"image/webp","resolution":"high"},
				{"type":"image","data":"EE==","mime_type":"image/png","annotations":[{"type":"image_metadata","reference_type":"mask"}]},
				{"type":"text","text":"change it"}]}
		]}`
	req, err := DecodeRequest([]byte(body))
	require.NoError(t, err)
	require.Equal(t, protocol.ImageIntent{Explicit: true, Edit: true, Count: 1, References: 2, Size: "8K"}, req.ImageIntent())
	require.Equal(t, "edit", req.Image.Operation)

	out, losses, err := EncodeRequest(req, ir.Dialect{})
	require.NoError(t, err)
	require.Empty(t, losses)
	require.JSONEq(t, body, string(out))
}

// TestImageIntent checks when a request asks for images.
func TestImageIntent(t *testing.T) {
	for fields, want := range map[string]protocol.ImageIntent{
		`"input":"x"`: {Count: 1},
		`"input":"x","response_format":{"type":"text"}`:                                                            {Count: 1},
		`"input":{"type":"image","data":"AA==","mime_type":"image/png"}`:                                           {Count: 1, Edit: true, References: 1},
		`"input":"x","response_format":{"type":"image"}`:                                                           {Explicit: true, Count: 1},
		`"input":"x","generation_config":{"image_config":{"task":"upscale","image_size":"4K"}}`:                    {Explicit: true, Count: 1, Size: "4K"},
		`"input":"x","generation_config":{"image_config":{}},"response_format":{"type":"image","image_size":"2K"}`: {Explicit: true, Count: 1, Size: "2K"},
	} {
		body := []byte(`{"model":"nano-banana-3",` + fields + `}`)
		req, err := DecodeRequest(body)
		require.NoError(t, err, fields)
		require.Equal(t, want, req.ImageIntent(), fields)
		req, err = DecodeImageRequest(body)
		require.NoError(t, err, fields)
		require.NotNil(t, req.Image, fields)
		require.NoError(t, ir.Validate(req), fields)
	}
}

// TestDecodeRequestInputShapes covers the documented short forms of input.
func TestDecodeRequestInputShapes(t *testing.T) {
	for name, input := range map[string]string{
		"string":       `"hello"`,
		"content":      `{"type":"text","text":"hello"}`,
		"content list": `[{"type":"text","text":"hello"}]`,
		"steps":        `[{"type":"user_input","content":[{"type":"text","text":"hello"}]}]`,
	} {
		t.Run(name, func(t *testing.T) {
			req, err := DecodeRequest([]byte(`{"model":"gemini-4-pro","input":` + input + `}`))
			require.NoError(t, err)
			require.False(t, *req.Store, "an omitted store must not keep the service default")
			require.Len(t, req.Messages, 1)
			require.Equal(t, ir.RoleUser, req.Messages[0].Role)
			require.Equal(t, "hello", req.Messages[0].Parts[0].Text)
		})
	}
}

// TestDecodeRequestRefusals checks that a field outside the subset is an error
// that names the field, and never disappears from the request.
func TestDecodeRequestRefusals(t *testing.T) {
	step := func(raw string) string { return `"input":[` + raw + `]` }
	for _, test := range []struct{ fields, want string }{
		{`"input":"x","store":true`, "store=true"},
		{`"input":"x","background":true`, "background=true"},
		{`"input":"x","previous_interaction_id":"v1_abc"`, "previous_interaction_id is not supported"},
		{`"input":"x","agent":"deep-research"`, "agent is not supported"},
		{`"input":"x","environment":{"type":"remote"}`, "environment is not supported"},
		{`"input":"x","webhook_config":{}`, "webhook_config is not supported"},
		{`"input":"x","service_tier":"flex"`, `service_tier "flex"`},
		{`"input":"x","service_tier":"priority"`, `service_tier "priority"`},
		{`"input":"x","cache_control":"auto"`, `cache_control mode "auto"`},
		{`"input":"x","cache_control":{"mode":"explicit"}`, `cache_control mode "explicit"`},
		{`"input":"x","cache_control":{"mode":"off","ttl":"1h"}`, "cache_control.ttl is not supported"},
		{`"input":"x","generation_config":{"top_k":4}`, "generation_config.top_k is not supported"},
		{`"input":"x","generation_config":{"speech_config":[]}`, "generation_config.speech_config is not supported"},
		{`"input":"x","generation_config":{"thinking_summaries":"all"}`, "thinking_summaries must be"},
		{`"input":"x","generation_config":{"tool_choice":"sometimes"}`, `mode "sometimes"`},
		{`"input":"x","generation_config":{"temperature":"hot"}`, "generation_config.temperature has an invalid value"},
		{`"input":"x","response_format":{"type":"image","mime_type":"image/webp"}`, `"image/webp"`},
		{`"input":"x","response_format":{"type":"image","delivery":"uri"}`, "response_format.delivery is not supported"},
		{`"input":"x","response_format":{"type":"image","image_size":"4K"},"generation_config":{"image_config":{"image_size":"1K"}}`, "contradicts"},
		{`"input":"x","generation_config":{"image_config":{"task":"animate"}}`, `task "animate"`},
		{`"input":"x","response_format":{"type":"audio"}`, `type "audio"`},
		{`"input":"x","response_format":{"type":"text","mime_type":"image/svg+xml"}`, `"image/svg+xml"`},
		{`"input":"x","response_format":[{"type":"image"},{"type":"image"}]`, "must not repeat the image type"},
		{`"input":"x","response_format":[]`, "must not be empty"},
		{`"input":"x","tools":[{"type":"google_search"}]`, `tool type "google_search"`},
		{`"input":"x","tools":[{"type":"code_execution"}]`, `tool type "code_execution"`},
		{`"input":"x","tools":[{"type":"function","name":"f","defer_loading":true}]`, "tools[0].defer_loading is not supported"},
		{`"input":"x","tools":[{"type":"function"}]`, "tools[0].name is required"},
		{`"input":{"type":"image","uri":"https://example.com/a.png"}`, "input.uri is not supported"},
		{`"input":{"type":"image","data":"AA=="}`, "needs data and an image mime_type"},
		{`"input":{"type":"image","data":"AA==","mime_type":"text/html"}`, "needs data and an image mime_type"},
		{step(`{"type":"system_input","content":[{"type":"image","data":"AA==","mime_type":"image/png"}]}`), "only text content"},
		{`"input":[{"type":"text","text":"x"},{"type":"video"}]`, `input[1]: content type "video"`},
		{`"input":[{"type":"text","text":"x"},{"type":"user_input","content":[]}]`, "not both"},
		{step(`{"type":"user_input","content":[{"type":"document"}]}`), `input[0].content[0]: content type "document"`},
		{step(`{"type":"user_input","content":[],"signature":"s"}`), "input[0].signature is not supported"},
		{step(`{"type":"system_input","added_tools":[]}`), "input[0].added_tools is not supported"},
		{step(`{"type":"google_search_call","id":"s"}`), `step type "google_search_call"`},
		{step(`{"type":"function_call","name":"f"}`), "needs an id and a name"},
		{step(`{"type":"function_call","id":"1","name":"f","arguments":"{}"}`), "arguments must be an object"},
		{step(`{"type":"function_result","result":"x"}`), "needs a call_id"},
		{step(`{"type":"function_result","call_id":"1"}`), "input[0].result is required"},
		{step(`{"type":"function_result","call_id":"1","result":[{"type":"image","data":"AA==","mime_type":"image/png"}]}`), "input[0].result[0]: only text content"},
		{`"input":[]`, "input must not be empty"},
		{`"input":4`, "input must be"},
		{`"store":false`, "input is required"},
	} {
		t.Run(test.fields, func(t *testing.T) {
			_, err := DecodeRequest([]byte(`{"model":"gemini-4-pro",` + test.fields + `}`))
			require.ErrorContains(t, err, test.want)
		})
	}
	_, err := DecodeRequest([]byte(`{"model":`))
	require.ErrorContains(t, err, "invalid JSON")
}
