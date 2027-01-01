package interactions

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// request_decode.go turns a client request into IR and refuses what the gateway
// cannot serve or bill. The service stores interactions unless told otherwise,
// and it charges for server tools, audio, video, and other service tiers in ways
// that the gateway's prices do not cover. An accepted request therefore uses only
// text, inline images, function tools, and the standard tier, and never refers to
// stored state.

const (
	// Extra members keep settings of this protocol that IR has no field for.
	extraStreamArguments   = "stream_function_call_arguments"
	extraThinkingSummaries = "thinking_summaries"
	extraSafetySettings    = "safety_settings"
	extraShortDescription  = "short_description"
	extraAnnotations       = "annotations"
	extraResult            = "result"
	extraResolution        = "resolution"
	extraSummary           = "summary"
	extraImageFormat       = "image_format"
	extraImageConfig       = "image_config"

	mimeJSON = "application/json"
	mimeText = "text/plain"
	mimePNG  = "image/png"
	mimeJPEG = "image/jpeg"
)

// stepFields lists the members that each accepted step type may have besides type.
var stepFields = map[string][]string{
	stepUserInput:      {"content"},
	stepSystemInput:    {"content"},
	stepModelOutput:    {"content"},
	stepThought:        {"signature", "summary"},
	stepFunctionCall:   {"id", "name", "arguments", "signature"},
	stepFunctionResult: {"call_id", "name", "result", "is_error"},
}

// wireRequest is the accepted part of a create request.
type wireRequest struct {
	Model             string           `json:"model"`              // requested model
	Input             jsontext.Value   `json:"input"`              // string, content, content list, or step list
	SystemInstruction string           `json:"system_instruction"` // leading instruction
	Tools             []jsontext.Value `json:"tools"`              // function declarations
	GenerationConfig  jsontext.Value   `json:"generation_config"`  // sampling, thinking, tool choice, and image task
	ResponseFormat    jsontext.Value   `json:"response_format"`    // text format, image format, or a list of both
	SafetySettings    jsontext.Value   `json:"safety_settings"`    // forwarded unchanged
	CacheControl      jsontext.Value   `json:"cache_control"`      // only "off"
	PromptCacheKey    string           `json:"prompt_cache_key"`   // cache routing key
	ServiceTier       string           `json:"service_tier"`       // only "standard"
	Stream            bool             `json:"stream"`             // deliver stream events
	Store             bool             `json:"store"`              // only false
	Background        bool             `json:"background"`         // only false
}

// wireTool is a function declaration.
type wireTool struct {
	Type             string         `json:"type"`                       // always "function"
	Name             string         `json:"name"`                       // function name
	Description      string         `json:"description,omitzero"`       // what the function does
	Parameters       jsontext.Value `json:"parameters,omitzero"`        // JSON Schema of the arguments
	ShortDescription string         `json:"short_description,omitzero"` // summary for deferred tools
	DeferLoading     bool           `json:"defer_loading,omitzero"`     // needs the server's tool search
}

// wireGenerationConfig holds model controls.
type wireGenerationConfig struct {
	Temperature       *float64       `json:"temperature,omitzero"`                    // sampling temperature
	TopP              *float64       `json:"top_p,omitzero"`                          // nucleus sampling
	Seed              *int64         `json:"seed,omitzero"`                           // sampling seed
	MaxOutputTokens   *int64         `json:"max_output_tokens,omitzero"`              // output limit
	StopSequences     []string       `json:"stop_sequences,omitzero"`                 // custom stop strings
	ToolChoice        jsontext.Value `json:"tool_choice,omitzero"`                    // mode or allowed tools
	StreamArguments   jsontext.Value `json:"stream_function_call_arguments,omitzero"` // split long arguments
	ThinkingLevel     string         `json:"thinking_level,omitzero"`                 // reasoning effort
	ThinkingSummaries string         `json:"thinking_summaries,omitzero"`             // "auto" or "none"
	ImageConfig       jsontext.Value `json:"image_config,omitzero"`                   // image task and geometry
}

// wireImageConfig selects a special image operation. It can also carry geometry,
// which response_format otherwise describes.
type wireImageConfig struct {
	Task        string `json:"task"`         // "svg_layering" or "upscale"
	AspectRatio string `json:"aspect_ratio"` // requested proportions
	ImageSize   string `json:"image_size"`   // requested size tier
}

// wireImageFormat is an image response format.
type wireImageFormat struct {
	Type        string `json:"type"`         // always "image"
	MIMEType    string `json:"mime_type"`    // PNG or JPEG
	AspectRatio string `json:"aspect_ratio"` // requested proportions
	ImageSize   string `json:"image_size"`   // requested size tier
	Background  string `json:"background"`   // transparent, opaque, or auto
}

// wireToolChoice is the object form of tool_choice.
type wireToolChoice struct {
	AllowedTools wireAllowedTools `json:"allowed_tools"` // functions the model may call
}

// wireAllowedTools limits a tool choice to some declared functions.
type wireAllowedTools struct {
	Mode  string   `json:"mode,omitzero"`  // selection mode, automatic when absent
	Tools []string `json:"tools,omitzero"` // function names
}

// wireFormat is a text response format.
type wireFormat struct {
	Type     string         `json:"type"`               // always "text"
	MIMEType string         `json:"mime_type,omitzero"` // plain text or JSON
	Schema   jsontext.Value `json:"schema,omitzero"`    // JSON Schema of the output
}

// DecodeRequest parses a client request into validated IR. Its error message is
// safe to show and names the refused field. Store is false in the result even
// when the client left it out, although the service itself would default to true.
// @project-doc docs/interfaces/gemini_upstream.md#gemini_interactions_review
func DecodeRequest(body []byte) (*ir.Request, error) {
	var wire wireRequest
	if err := decodeStrict("", body, &wire); err != nil {
		return nil, err
	}
	if err := wire.refuse(); err != nil {
		return nil, err
	}
	req := &ir.Request{Model: wire.Model, Stream: wire.Stream, Store: new(false), CacheKey: wire.PromptCacheKey}
	if wire.SystemInstruction != "" {
		req.System = []ir.Part{{Kind: ir.PartText, Text: wire.SystemInstruction}}
	}
	extra := map[string]jsontext.Value{}
	if !isNull(wire.SafetySettings) {
		extra[extraSafetySettings] = compact(wire.SafetySettings)
	}
	var err error
	if req.Messages, err = decodeInput(wire.Input); err != nil {
		return nil, err
	}
	if req.Tools, err = decodeTools(wire.Tools); err != nil {
		return nil, err
	}
	if err := decodeGenerationConfig(req, wire.GenerationConfig, extra); err != nil {
		return nil, err
	}
	if err := decodeResponseFormat(req, wire.ResponseFormat, extra); err != nil {
		return nil, err
	}
	req.Extra = newExtra(extra)
	ir.Link(req)
	setImageOperation(req)
	if err := ir.Validate(req); err != nil {
		return nil, err
	}
	return req, nil
}

// DecodeImageRequest parses a request for a model that answers with images even
// when the client did not ask for them.
func DecodeImageRequest(body []byte) (*ir.Request, error) {
	req, err := DecodeRequest(body)
	if err != nil {
		return nil, err
	}
	if req.Image == nil {
		req.Image = &ir.ImageOptions{N: 1}
		setImageOperation(req)
	}
	return req, nil
}

// setImageOperation tells a new image from a change of the given ones.
func setImageOperation(req *ir.Request) {
	if req.Image == nil {
		return
	}
	req.Image.Operation = "generate"
	if len(req.ImageReferences()) > 0 {
		req.Image.Operation = "edit"
	}
}

// DecodeRequest parses a client request for the shared conversion pipeline.
func (Codec) DecodeRequest(body []byte) (*ir.Request, error) { return DecodeRequest(body) }

// refuse reports top-level settings that need stored state or other prices.
func (r *wireRequest) refuse() error {
	switch {
	case r.Store:
		return errors.New("store=true is not supported by this gateway; interactions are never stored")
	case r.Background:
		return errors.New("background=true is not supported by this gateway")
	case r.ServiceTier != "" && r.ServiceTier != "standard":
		return fmt.Errorf("service_tier %q is not supported by this gateway; use standard or leave it out", r.ServiceTier)
	}
	if isNull(r.CacheControl) {
		return nil
	}
	var mode string
	if r.CacheControl.Kind() != '"' {
		var control struct {
			Mode string `json:"mode"`
		}
		if err := decodeStrict("cache_control", r.CacheControl, &control); err != nil {
			return err
		}
		mode = control.Mode
	} else if err := decodeStrict("cache_control", r.CacheControl, &mode); err != nil {
		return err
	}
	if mode != "off" {
		return fmt.Errorf("cache_control mode %q is not supported by this gateway; only off is", mode)
	}
	return nil
}

// decodeInput accepts the four documented input shapes. A string, a content
// block, and a content list are all one user turn.
func decodeInput(raw jsontext.Value) ([]ir.Message, error) {
	if isNull(raw) {
		return nil, errors.New("input is required")
	}
	switch raw.Kind() {
	case '"':
		var text string
		if err := decodeStrict("input", raw, &text); err != nil {
			return nil, err
		}
		return []ir.Message{{Role: ir.RoleUser, Parts: []ir.Part{{Kind: ir.PartText, Text: text}}}}, nil
	case '{':
		part, err := decodeContent("input", raw)
		if err != nil {
			return nil, err
		}
		return []ir.Message{{Role: ir.RoleUser, Parts: []ir.Part{part}}}, nil
	case '[':
	default:
		return nil, errors.New("input must be a string, a content block, or a list")
	}
	var items []jsontext.Value
	if err := decodeStrict("input", raw, &items); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, errors.New("input must not be empty")
	}
	var messages []ir.Message
	var contents []ir.Part
	for i, item := range items {
		path := fmt.Sprintf("input[%d]", i)
		kind, err := itemType(path, item)
		if err != nil {
			return nil, err
		}
		switch kind {
		case "text", "image", "audio", "video", "document":
			part, err := decodeContent(path, item)
			if err != nil {
				return nil, err
			}
			contents = append(contents, part)
		default:
			message, err := decodeStep(path, kind, item)
			if err != nil {
				return nil, err
			}
			messages = append(messages, message)
		}
	}
	if len(contents) == 0 {
		return messages, nil
	}
	if len(messages) > 0 {
		return nil, errors.New("input must contain either content blocks or steps, not both")
	}
	return []ir.Message{{Role: ir.RoleUser, Parts: contents}}, nil
}

// itemType reads the discriminator of a list item before its shape is known.
func itemType(path string, raw jsontext.Value) (string, error) {
	var item struct {
		Type string `json:"type"`
	}
	if raw.Kind() != '{' || unmarshal(raw, &item) != nil || item.Type == "" {
		return "", fmt.Errorf("%s must be an object with a type", path)
	}
	return item.Type, nil
}

// decodeContent reads one text or inline image block. Other media needs separate
// accounting and is refused.
func decodeContent(path string, raw jsontext.Value) (ir.Part, error) {
	kind, err := itemType(path, raw)
	if err != nil {
		return ir.Part{}, err
	}
	switch kind {
	case contentText:
		var block wireText
		if err := decodeStrict(path, raw, &block); err != nil {
			return ir.Part{}, err
		}
		return textPart(block), nil
	case contentImage:
		var block wireImage
		if err := decodeStrict(path, raw, &block); err != nil {
			return ir.Part{}, err
		}
		if block.URI != "" {
			return ir.Part{}, fmt.Errorf("%s.uri is not supported by this gateway; send the image in data", path)
		}
		if block.Data == "" || !strings.HasPrefix(block.MIMEType, "image/") {
			return ir.Part{}, fmt.Errorf("%s: an image needs data and an image mime_type", path)
		}
		return imagePart(block), nil
	default:
		return ir.Part{}, fmt.Errorf("%s: content type %q is not supported by this gateway; only text and image are", path, kind)
	}
}

// decodeTextContents reads blocks at a place where only text has a meaning.
func decodeTextContents(path string, items []jsontext.Value) ([]ir.Part, error) {
	parts, err := decodeContents(path, items)
	for i, part := range parts {
		if part.Kind != ir.PartText {
			return nil, fmt.Errorf("%s[%d]: only text content is supported here", path, i)
		}
	}
	return parts, err
}

// decodeStep turns one step into one message, so the encoder can restore the
// same step list. Steps written by server-side tools are refused.
func decodeStep(path, kind string, raw jsontext.Value) (ir.Message, error) {
	fields, known := stepFields[kind]
	if !known {
		return ir.Message{}, fmt.Errorf("%s: step type %q is not supported by this gateway", path, kind)
	}
	var members map[string]jsontext.Value
	if err := decodeClient(path, raw, &members); err != nil {
		return ir.Message{}, err
	}
	for _, name := range slices.Sorted(maps.Keys(members)) {
		if name != "type" && !slices.Contains(fields, name) && !isNull(members[name]) {
			return ir.Message{}, unsupported(path + "." + name)
		}
	}
	var step wireStep
	if err := decodeStrict(path, raw, &step); err != nil {
		return ir.Message{}, err
	}
	decode := decodeContents
	if kind == stepSystemInput {
		decode = decodeTextContents
	}
	content, err := decode(path+".content", step.Content)
	if err != nil {
		return ir.Message{}, err
	}
	switch kind {
	case stepUserInput:
		return ir.Message{Role: ir.RoleUser, Parts: content}, nil
	case stepSystemInput:
		return ir.Message{Role: ir.RoleDeveloper, Parts: content}, nil
	case stepModelOutput:
		return ir.Message{Role: ir.RoleAssistant, Parts: content}, nil
	case stepThought:
		// A thought may show draft images, and the client sends back what it got.
		if _, err := decodeContents(path+".summary", step.Summary); err != nil {
			return ir.Message{}, err
		}
		part, err := thoughtPart(step)
		return ir.Message{Role: ir.RoleAssistant, Parts: []ir.Part{part}}, err
	case stepFunctionCall:
		if step.ID == "" || step.Name == "" {
			return ir.Message{}, fmt.Errorf("%s: function_call needs an id and a name", path)
		}
		if !isNull(step.Arguments) && step.Arguments.Kind() != '{' {
			return ir.Message{}, fmt.Errorf("%s.arguments must be an object", path)
		}
		return ir.Message{Role: ir.RoleAssistant, Parts: []ir.Part{callPart(step)}}, nil
	default:
		part, err := decodeFunctionResult(path, step)
		if err != nil {
			return ir.Message{}, err
		}
		return ir.Message{Role: ir.RoleTool, Parts: []ir.Part{part}}, nil
	}
}

func decodeContents(path string, items []jsontext.Value) ([]ir.Part, error) {
	parts := make([]ir.Part, 0, len(items))
	for i, item := range items {
		part, err := decodeContent(fmt.Sprintf("%s[%d]", path, i), item)
		if err != nil {
			return nil, err
		}
		parts = append(parts, part)
	}
	return parts, nil
}

// decodeFunctionResult reads the three result forms. The object form also keeps
// its JSON, because text alone cannot say that it was an object.
func decodeFunctionResult(path string, step wireStep) (ir.Part, error) {
	if step.CallID == "" {
		return ir.Part{}, fmt.Errorf("%s: function_result needs a call_id", path)
	}
	result := &ir.ToolResult{CallID: step.CallID, IsError: step.IsError}
	if step.Name != "" {
		result.Tool = ir.ToolRef{Kind: ir.ToolFunction, Name: step.Name}
	}
	part := ir.Part{Kind: ir.PartToolResult, Result: result}
	path += ".result"
	if isNull(step.Result) {
		return ir.Part{}, fmt.Errorf("%s is required", path)
	}
	switch step.Result.Kind() {
	case '"':
		var text string
		if err := decodeStrict(path, step.Result, &text); err != nil {
			return ir.Part{}, err
		}
		result.Content = []ir.Part{{Kind: ir.PartText, Text: text}}
	case '[':
		var items []jsontext.Value
		if err := decodeStrict(path, step.Result, &items); err != nil {
			return ir.Part{}, err
		}
		content, err := decodeTextContents(path, items)
		if err != nil {
			return ir.Part{}, err
		}
		result.Content = content
	case '{':
		raw := compact(step.Result)
		result.Content = []ir.Part{{Kind: ir.PartText, Text: string(raw)}}
		part.Extra = newExtra(map[string]jsontext.Value{extraResult: raw})
	default:
		return ir.Part{}, fmt.Errorf("%s must be a string, a content list, or an object", path)
	}
	return part, nil
}

// decodeTools accepts function declarations. Server-side tools have their own
// charges, and deferred loading depends on the server's tool search.
func decodeTools(tools []jsontext.Value) ([]ir.Tool, error) {
	out := make([]ir.Tool, 0, len(tools))
	for i, raw := range tools {
		path := fmt.Sprintf("tools[%d]", i)
		kind, err := itemType(path, raw)
		if err != nil {
			return nil, err
		}
		if kind != "function" {
			return nil, fmt.Errorf("%s: tool type %q is not supported by this gateway; only function is", path, kind)
		}
		var tool wireTool
		if err := decodeStrict(path, raw, &tool); err != nil {
			return nil, err
		}
		if tool.DeferLoading {
			return nil, unsupported(path + ".defer_loading")
		}
		if strings.TrimSpace(tool.Name) == "" {
			return nil, fmt.Errorf("%s.name is required", path)
		}
		decoded := ir.Tool{Kind: ir.ToolFunction, Name: tool.Name, Description: tool.Description}
		if !isNull(tool.Parameters) {
			decoded.InputSchema = compact(tool.Parameters)
		}
		if tool.ShortDescription != "" {
			raw, err := marshal(tool.ShortDescription)
			if err != nil {
				return nil, err
			}
			decoded.Extra = newExtra(map[string]jsontext.Value{extraShortDescription: raw})
		}
		out = append(out, decoded)
	}
	return out, nil
}

// decodeGenerationConfig fills the model controls of req and adds the settings
// without an IR field to extra.
func decodeGenerationConfig(req *ir.Request, raw jsontext.Value, extra map[string]jsontext.Value) error {
	if isNull(raw) {
		return nil
	}
	var config wireGenerationConfig
	if err := decodeStrict("generation_config", raw, &config); err != nil {
		return err
	}
	req.Sampling = ir.Sampling{Temperature: config.Temperature, TopP: config.TopP, Seed: config.Seed}
	req.MaxOutputTokens = config.MaxOutputTokens
	req.Stop = config.StopSequences
	if !isNull(config.StreamArguments) {
		if kind := config.StreamArguments.Kind(); kind != 't' && kind != 'f' {
			return errors.New("generation_config.stream_function_call_arguments has an invalid value")
		}
		extra[extraStreamArguments] = config.StreamArguments
	}
	if err := decodeImageConfig(req, config.ImageConfig, extra); err != nil {
		return err
	}
	reasoning := ir.ReasoningConfig{Effort: config.ThinkingLevel}
	switch config.ThinkingSummaries {
	case "":
	case "auto":
		reasoning.Summary = config.ThinkingSummaries
	case "none":
		extra[extraThinkingSummaries] = jsontext.Value(`"none"`)
	default:
		return errors.New("generation_config.thinking_summaries must be auto or none")
	}
	if reasoning != (ir.ReasoningConfig{}) {
		req.Reasoning = &reasoning
	}
	if isNull(config.ToolChoice) {
		return nil
	}
	choice := wireAllowedTools{Mode: "auto"}
	path := "generation_config.tool_choice"
	if config.ToolChoice.Kind() == '"' {
		if err := decodeStrict(path, config.ToolChoice, &choice.Mode); err != nil {
			return err
		}
	} else {
		object := wireToolChoice{AllowedTools: choice}
		if err := decodeStrict(path, config.ToolChoice, &object); err != nil {
			return err
		}
		choice = object.AllowedTools
	}
	decoded := ir.ToolChoice{}
	switch choice.Mode {
	case "auto":
		decoded.Mode = ir.ToolChoiceAuto
	case "validated":
		decoded.Mode, decoded.Validated = ir.ToolChoiceAuto, true
	case "any":
		decoded.Mode = ir.ToolChoiceRequired
	case "none":
		decoded.Mode = ir.ToolChoiceNone
	default:
		return fmt.Errorf("%s mode %q is not supported by this gateway", path, choice.Mode)
	}
	for _, name := range choice.Tools {
		decoded.AllowedTools = append(decoded.AllowedTools, ir.ToolRef{Kind: ir.ToolFunction, Name: name})
	}
	req.ToolChoice = &decoded
	return nil
}

// decodeImageConfig reads the image task. A task asks for image output even when
// response_format is left out.
func decodeImageConfig(req *ir.Request, raw jsontext.Value, extra map[string]jsontext.Value) error {
	if isNull(raw) {
		return nil
	}
	path := "generation_config.image_config"
	var config wireImageConfig
	if err := decodeStrict(path, raw, &config); err != nil {
		return err
	}
	switch config.Task {
	case "", "svg_layering", "upscale":
	default:
		return fmt.Errorf("%s.task %q is not supported by this gateway", path, config.Task)
	}
	req.Image = &ir.ImageOptions{N: 1, Size: config.ImageSize, AspectRatio: config.AspectRatio}
	extra[extraImageConfig] = compact(raw)
	return nil
}

// decodeResponseFormat accepts one text format, one image format, or a list with
// one of each. Every other format produces media without a price.
func decodeResponseFormat(req *ir.Request, raw jsontext.Value, extra map[string]jsontext.Value) error {
	if isNull(raw) {
		return nil
	}
	path := "response_format"
	formats := []jsontext.Value{raw}
	if raw.Kind() == '[' {
		if err := decodeStrict(path, raw, &formats); err != nil {
			return err
		}
		if len(formats) == 0 {
			return fmt.Errorf("%s must not be empty", path)
		}
	}
	for _, format := range formats {
		kind, err := itemType(path, format)
		if err != nil {
			return err
		}
		switch {
		case kind == contentText && req.Output == nil:
			req.Output, err = decodeTextFormat(path, format)
		case kind == contentImage && extra[extraImageFormat] == nil:
			err = decodeImageFormat(path, req, format, extra)
		case kind == contentText || kind == contentImage:
			err = fmt.Errorf("%s must not repeat the %s type", path, kind)
		default:
			err = fmt.Errorf("%s type %q is not supported by this gateway; only text and image are", path, kind)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// decodeTextFormat reads plain text or JSON output. Text MIME types that carry
// drawings are refused.
func decodeTextFormat(path string, raw jsontext.Value) (*ir.OutputFormat, error) {
	var format wireFormat
	if err := decodeStrict(path, raw, &format); err != nil {
		return nil, err
	}
	hasSchema := !isNull(format.Schema)
	switch {
	case hasSchema && (format.MIMEType == "" || format.MIMEType == mimeJSON):
		return &ir.OutputFormat{Kind: "json_schema", Schema: compact(format.Schema)}, nil
	case !hasSchema && format.MIMEType == mimeJSON:
		return &ir.OutputFormat{Kind: "json_object"}, nil
	case !hasSchema && (format.MIMEType == "" || format.MIMEType == mimeText):
		return &ir.OutputFormat{Kind: "text"}, nil
	default:
		return nil, fmt.Errorf("%s with MIME type %q is not supported by this gateway", path, format.MIMEType)
	}
}

// decodeImageFormat records the requested image. Its size sets the price, so a
// size that contradicts image_config is refused.
func decodeImageFormat(path string, req *ir.Request, raw jsontext.Value, extra map[string]jsontext.Value) error {
	var format wireImageFormat
	if err := decodeStrict(path, raw, &format); err != nil {
		return err
	}
	if format.MIMEType != "" && format.MIMEType != mimePNG && format.MIMEType != mimeJPEG {
		return fmt.Errorf("%s with MIME type %q is not supported by this gateway", path, format.MIMEType)
	}
	if req.Image == nil {
		req.Image = &ir.ImageOptions{N: 1}
	}
	if format.ImageSize != "" {
		if req.Image.Size != "" && req.Image.Size != format.ImageSize {
			return fmt.Errorf("%s.image_size contradicts generation_config.image_config.image_size", path)
		}
		req.Image.Size = format.ImageSize
	}
	if format.AspectRatio != "" {
		req.Image.AspectRatio = format.AspectRatio
	}
	req.Image.Background = format.Background
	extra[extraImageFormat] = compact(raw)
	return nil
}

// imagePart converts an inline image block.
func imagePart(block wireImage) ir.Part {
	members := map[string]jsontext.Value{}
	if !isNull(block.Annotations) {
		members[extraAnnotations] = compact(block.Annotations)
	}
	if !isNull(block.Resolution) {
		members[extraResolution] = compact(block.Resolution)
	}
	return ir.Part{
		Kind:  ir.PartMedia,
		Media: &ir.Media{Type: ir.MediaImage, Source: ir.MediaSourceBase64, MIME: block.MIMEType, Data: block.Data},
		Extra: newExtra(members),
	}
}

// thoughtPart converts a complete thought step. A summary with images is also
// kept as received, because reasoning segments hold only text.
func thoughtPart(step wireStep) (ir.Part, error) {
	reasoning := &ir.Reasoning{Summary: true, Token: replayToken(step.Signature)}
	part := ir.Part{Kind: ir.PartReasoning, Reasoning: reasoning}
	for _, raw := range step.Summary {
		var block wireText
		if err := unmarshal(raw, &block); err != nil {
			return ir.Part{}, err
		}
		if block.Type == contentText {
			reasoning.Segments = append(reasoning.Segments, block.Text)
		}
	}
	if len(reasoning.Segments) == len(step.Summary) {
		return part, nil
	}
	raw, err := marshal(step.Summary)
	part.Extra = newExtra(map[string]jsontext.Value{extraSummary: raw})
	return part, err
}

// textPart converts a text block.
func textPart(block wireText) ir.Part {
	part := ir.Part{Kind: ir.PartText, Text: block.Text}
	if !isNull(block.Annotations) {
		part.Extra = newExtra(map[string]jsontext.Value{extraAnnotations: compact(block.Annotations)})
	}
	return part
}

// callPart converts a complete function_call step.
func callPart(step wireStep) ir.Part {
	arguments := emptyArgument
	if !isNull(step.Arguments) {
		arguments = string(compact(step.Arguments))
	}
	return ir.Part{Kind: ir.PartToolCall, Call: &ir.ToolCall{
		CallID:    step.ID,
		Tool:      ir.ToolRef{Kind: ir.ToolFunction, Name: step.Name},
		Arguments: arguments,
		Token:     replayToken(step.Signature),
	}}
}

// replayToken wraps a signature, which must reach the service unchanged.
func replayToken(signature string) *ir.ReplayToken {
	if signature == "" {
		return nil
	}
	return &ir.ReplayToken{Data: signature}
}

func newExtra(members map[string]jsontext.Value) ir.Extra {
	if len(members) == 0 {
		return ir.Extra{}
	}
	return ir.Extra{Origin: protocol.ProtocolGeminiInteractions, Members: members}
}
