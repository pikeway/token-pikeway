package openai

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/codec/images"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// TestCodexImagesModels keeps unknown models on the hosted tool, and never
// lets a 2.6 model reach it.
func TestCodexImagesModels(t *testing.T) {
	for model, want := range map[string][2]bool{
		"gpt-image-2":                    {true, false},
		"gpt-image-2.5-flare-2026-09-08": {true, false},
		"GPT-Image-2.6":                  {true, true},
		"gpt-image-2.6-flare":            {true, true},
		"gpt-image-2.60":                 {false, false},
		"gpt-image-1":                    {false, false},
	} {
		require.Equal(t, want, [2]bool{UsesCodexImages(model), RequiresCodexImages(model)}, model)
	}
	require.True(t, CodexImagesUnavailable(http.StatusNotFound, []byte(`{"detail":"Not Found"}`)))
	require.False(t, CodexImagesUnavailable(http.StatusNotFound, []byte(`{"error":{"code":"model_not_found","message":"The model does not exist"}}`)))
	require.False(t, CodexImagesUnavailable(http.StatusBadRequest, nil))
}

// TestBuildCodexImagesRequest sends modeled fields and JSON references only.
func TestBuildCodexImagesRequest(t *testing.T) {
	parsed, err := upstream.ParseImageRequest(upstream.OpenAIImagesEditsEndpoint, "application/json", []byte(
		`{"model":"alias","prompt":"p","n":2,"size":"1024x1024","response_format":"url","partial_images":1,"input_fidelity":"high","svg":{"a":1},"user":"u","image":"https://example.com/a.png","mask":"https://example.com/m.png","markup":"data:image/png;base64,aw=="}`))
	require.NoError(t, err)
	body, err := BuildCodexImagesRequest(parsed.Request, "gpt-image-2")
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"gpt-image-2","prompt":"p","n":2,"size":"1024x1024","input_fidelity":"high","svg":{"a":1},"images":[{"image_url":"https://example.com/a.png"}],"mask":{"image_url":"https://example.com/m.png"},"markup":{"image_url":"data:image/png;base64,aw=="}}`, string(body))

	// The hosted tool has no markup input and must not lose it silently.
	_, err = BuildOpenAIImagesResponsesRequest(parsed.Request, "gpt-image-1", "driver")
	require.ErrorContains(t, err, "markup")

	parsed, err = upstream.ParseImageRequest(upstream.OpenAIImagesGenerationsEndpoint, "application/json", []byte(`{"prompt":"p","stream":true,"partial_images":2}`))
	require.NoError(t, err)
	body, err = BuildCodexImagesRequest(parsed.Request, "gpt-image-2")
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"gpt-image-2","prompt":"p","stream":true,"partial_images":2}`, string(body))
}

// TestCodexImagesBody names the requested model and honours url delivery.
func TestCodexImagesBody(t *testing.T) {
	doc, _, err := images.DecodeDocument([]byte(`{"created":1,"model":"internal","output_format":"webp","data":[{"b64_json":"YQ==","model":"internal"}]}`))
	require.NoError(t, err)
	body := CodexImagesBody(doc, "url", "public")
	require.JSONEq(t, `{"created":1,"model":"public","output_format":"webp","data":[{"url":"data:image/webp;base64,YQ==","model":"public"}]}`, string(body))
	require.False(t, gjson.GetBytes(CodexImagesBody(doc, "", ""), "data.0.url").Exists())
}

// TestImagesStreamCompletedUsageIsOneLine keeps a pretty-printed usage object
// inside the single data line of its event.
func TestImagesStreamCompletedUsageIsOneLine(t *testing.T) {
	payload := BuildOpenAIImagesStreamCompletedPayload("image_generation.completed", OpenAIResponsesImageResult{Result: "YQ=="}, "", 1, []byte("{\n  \"input_tokens\": 1\n}"), time.Now)
	require.NotContains(t, string(payload), "\n")
	require.EqualValues(t, 1, gjson.GetBytes(payload, "usage.input_tokens").Int())
}
