package images

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// wire.go defines the JSON boundary of Images. The public multipart entry
// constructs the same IR from validated uploads and retains raw native input.

// Codec distinguishes generation from editing even when a request is invalid.
type Codec struct {
	Protocol protocol.ProtocolID
}

// wireReference contains one JSON source, mask or markup image.
type wireReference struct {
	FileID jsontext.Value `json:"file_id"`
	URL    string         `json:"image_url"`
	Plain  string         `json:"url"`
}

// decodeReference accepts an image object or a bare URL string.
func decodeReference(raw jsontext.Value, field string) (*ir.Media, error) {
	var ref wireReference
	target := any(&ref)
	if raw.Kind() == '"' {
		target = &ref.URL
	}
	if err := json.Unmarshal(raw, target, jsontext.AllowInvalidUTF8(true)); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", field, err)
	}
	if url := cmp.Or(strings.TrimSpace(ref.URL), strings.TrimSpace(ref.Plain)); url != "" {
		return ir.ImageReference(url), nil
	}
	if ref.FileID != nil {
		return nil, fmt.Errorf("%s.file_id is not supported (use %s.image_url instead)", field, field)
	}
	return nil, fmt.Errorf("%s.image_url is required", field)
}

// decodeReferences reads the images array and its single-image spelling. An
// omitted or null member selects no image.
func decodeReferences(raw jsontext.Value) ([]ir.Part, error) {
	if raw == nil || raw.Kind() == 'n' {
		return nil, nil
	}
	items := []jsontext.Value{raw}
	if raw.Kind() == '[' {
		items = nil
		if err := json.Unmarshal(raw, &items, jsontext.AllowInvalidUTF8(true)); err != nil {
			return nil, err
		}
	}
	parts := make([]ir.Part, 0, len(items))
	for _, item := range items {
		media, err := decodeReference(item, "images[]")
		if err != nil {
			return nil, err
		}
		parts = append(parts, ir.Part{Kind: ir.PartMedia, Media: media})
	}
	return parts, nil
}

// wireRequest decodes controls without coercing extension numbers.
type wireRequest struct {
	Model             string                    `json:"model"`
	Prompt            string                    `json:"prompt"`
	Stream            bool                      `json:"stream"`
	N                 *int                      `json:"n"`
	Size              string                    `json:"size"`
	Quality           string                    `json:"quality"`
	Style             string                    `json:"style"`
	Background        string                    `json:"background"`
	Complexity        string                    `json:"complexity"`
	InputFidelity     string                    `json:"input_fidelity"`
	Moderation        string                    `json:"moderation"`
	OutputFormat      string                    `json:"output_format"`
	ResponseFormat    string                    `json:"response_format"`
	OutputCompression *int                      `json:"output_compression"`
	FrameCount        *int                      `json:"frame_count"`
	FrameDurationMS   *int                      `json:"frame_duration_ms"`
	PartialImages     *int                      `json:"partial_images"`
	Images            jsontext.Value            `json:"images"`
	Image             jsontext.Value            `json:"image"`
	Mask              jsontext.Value            `json:"mask"`
	Markup            jsontext.Value            `json:"markup"`
	Unknown           map[string]jsontext.Value `json:",embed"`
}

// DecodeRequest accepts JSON input. Multipart transport is unpacked outside
// the codec so retries do not reparse large uploads.
func (c Codec) DecodeRequest(body []byte) (*ir.Request, error) {
	if err := wirejson.ValidateRequestObject(body); err != nil {
		return nil, err
	}
	var raw wireRequest
	if err := json.Unmarshal(body, &raw, jsontext.AllowInvalidUTF8(true)); err != nil {
		return nil, err
	}
	o := &ir.ImageOptions{
		Operation: "generate", N: 1, Size: strings.TrimSpace(raw.Size),
		Quality: strings.TrimSpace(raw.Quality), Style: strings.TrimSpace(raw.Style),
		Background: strings.TrimSpace(raw.Background), Complexity: strings.TrimSpace(raw.Complexity),
		Moderation: strings.TrimSpace(raw.Moderation), InputFidelity: strings.TrimSpace(raw.InputFidelity),
		OutputFormat: strings.TrimSpace(raw.OutputFormat), ResponseFormat: strings.ToLower(strings.TrimSpace(raw.ResponseFormat)),
		OutputCompression: raw.OutputCompression, FrameCount: raw.FrameCount, FrameDurationMS: raw.FrameDurationMS, PartialImages: raw.PartialImages,
	}
	if raw.N != nil {
		if *raw.N < 1 {
			return nil, errors.New("n must be positive")
		}
		o.N = *raw.N
	}
	parts := []ir.Part{{Kind: ir.PartText, Text: strings.TrimSpace(raw.Prompt)}}
	for _, field := range []jsontext.Value{raw.Images, raw.Image} {
		refs, err := decodeReferences(field)
		if err != nil {
			return nil, err
		}
		parts = append(parts, refs...)
	}
	// References turn a generation into an edit while its entry stays the
	// generations endpoint, which owns response shape and event names.
	if len(parts) > 1 {
		o.Operation = "edit"
	}
	for _, field := range []struct {
		name  string
		raw   jsontext.Value
		media **ir.Media
	}{{"mask", raw.Mask, &o.Mask}, {"markup", raw.Markup, &o.Markup}} {
		if field.raw == nil || field.raw.Kind() == 'n' {
			continue
		}
		media, err := decodeReference(field.raw, field.name)
		if err != nil {
			return nil, err
		}
		*field.media = media
	}
	if len(parts) == 1 && (c.Protocol == protocol.ProtocolImagesEdits || o.Mask != nil || o.Markup != nil) {
		return nil, errors.New("images[].image_url is required")
	}
	if o.Mask != nil {
		o.Operation = "inpaint"
	}
	if c.Protocol != protocol.ProtocolImagesEdits {
		// Other spellings would reach a provider unread, without moderation or
		// routing having seen the image.
		for key := range raw.Unknown {
			if protocol.ImageEditField(key) {
				return nil, fmt.Errorf("unsupported image input field %q (use images, mask or markup)", key)
			}
		}
	}
	req := &ir.Request{Model: strings.TrimSpace(raw.Model), Stream: raw.Stream, Image: o, Messages: []ir.Message{{Role: ir.RoleUser, Parts: parts}}}
	if len(raw.Unknown) > 0 {
		req.Extra = ir.Extra{Origin: c.Protocol, Members: raw.Unknown}
	}
	return req, ir.Validate(req)
}
