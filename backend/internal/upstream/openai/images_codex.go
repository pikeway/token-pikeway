package openai

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/codec/images"
	"github.com/TokenFlux/TokenRouter/internal/protocol/convert"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// images_codex.go speaks to the native Images endpoints of the Codex backend.
// They take JSON for edits as well and answer with ordinary Images documents
// or events, so the shared native readers apply. The hosted image tool of the
// Responses endpoint remains the route for other models and the fallback.

// UsesCodexImages lists the models served by the native endpoints. An unknown
// future model keeps using the hosted tool.
func UsesCodexImages(model string) bool {
	if RequiresCodexImages(model) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "gpt-image-1.5", "gpt-image-2",
		"gpt-image-2.5-flare", "gpt-image-2.5-sunburst",
		"gpt-image-2.5-flare-2026-09-08", "gpt-image-2.5-sunburst-2026-09-08":
		return true
	}
	return false
}

// RequiresCodexImages reports a model the hosted tool cannot select: it would
// answer with its own image model at the requested model's price.
func RequiresCodexImages(model string) bool {
	model = strings.ToLower(strings.TrimSpace(model))
	return model == "gpt-image-2.6" || strings.HasPrefix(model, "gpt-image-2.6-")
}

// CodexImagesURL derives the native endpoint from the Responses endpoint of
// the same backend.
func CodexImagesURL(responsesURL string, edit bool) string {
	base := strings.TrimSuffix(responsesURL, "/responses")
	if edit {
		return base + "/images/edits"
	}
	return base + "/images/generations"
}

// CodexImagesUnavailable reports a missing endpoint, which has generated
// nothing. A rejected model is an ordinary failure of the provider.
func CodexImagesUnavailable(status int, body []byte) bool {
	return status == http.StatusMethodNotAllowed || status == http.StatusNotFound && !upstream.IsModelNotFoundError(status, body)
}

// BuildCodexImagesRequest encodes parsed fields only, so a client cannot add
// unknown members to a subscription request.
func BuildCodexImagesRequest(parsed *ir.Request, model string) ([]byte, error) {
	if parsed == nil || parsed.Image == nil {
		return nil, fmt.Errorf("parsed images request is required")
	}
	req := *parsed
	req.Model = model
	target := protocol.ProtocolImagesGenerations
	if parsed.Image.Operation != "generate" {
		target = protocol.ProtocolImagesEdits
	}
	body, _, _, err := convert.EncodeImageRequest(&req, convert.Route{
		Client: target, Upstream: target, Dialect: ir.Dialect{Image: ir.ImageDialect{Codex: true}},
	})
	return body, err
}

// CodexImagesBody adapts a buffered document to the client: the endpoint has
// no response_format, and it names its internal model.
func CodexImagesBody(doc *images.Document, responseFormat, model string) []byte {
	body := doc.Body
	set := func(path string) {
		if gjson.GetBytes(body, path).Exists() && model != "" {
			body, _ = sjson.SetBytes(body, path, model)
		}
	}
	set("model")
	for i, item := range doc.Items {
		path := fmt.Sprintf("data.%d.", i)
		set(path + "model")
		if responseFormat != "url" || len(item.Encoded) == 0 {
			continue
		}
		format := item.Format
		if format == "" {
			format = gjson.GetBytes(body, "output_format").String()
		}
		body, _ = sjson.SetBytes(body, path+"url", "data:"+ir.ImageMIME(format)+";base64,"+string(item.Encoded))
		body, _ = sjson.DeleteBytes(body, path+"b64_json")
	}
	return body
}

// CollectCodexImages reads the finished images of a buffered document.
func CollectCodexImages(body []byte) (ir.ImageOutput, error) {
	var out ir.ImageOutput
	doc, failure, err := images.DecodeDocument(body)
	if err != nil {
		return out, err
	}
	if failure != nil {
		return out, fmt.Errorf("upstream image error: %s", upstream.ExtractErrorMessage(body))
	}
	for _, item := range doc.Items {
		if len(item.Encoded) == 0 {
			continue
		}
		format := item.Format
		if format == "" {
			format = gjson.GetBytes(body, "output_format").String()
		}
		out.Parts = append(out.Parts, ir.Part{Kind: ir.PartMedia, Media: &ir.Media{
			Type: ir.MediaImage, Source: ir.MediaSourceBase64, MIME: ir.ImageMIME(format), Data: string(item.Encoded), RevisedPrompt: item.RevisedPrompt,
		}})
	}
	return out, nil
}
