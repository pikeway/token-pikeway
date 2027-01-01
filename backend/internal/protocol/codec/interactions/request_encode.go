package interactions

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// request_encode.go writes the upstream request. Only an Interactions client can
// reach this protocol, so every IR value came from DecodeRequest and converts
// back without loss. Two settings do not depend on the client: nothing is stored,
// and cache writes are off, because the service bills them without reporting how
// many tokens were written.

// wireRequestWrite is the upstream create request.
type wireRequestWrite struct {
	Model             string                `json:"model"`                       // upstream model
	Input             []wireStep            `json:"input"`                       // complete history
	SystemInstruction string                `json:"system_instruction,omitzero"` // leading instruction
	Tools             []wireTool            `json:"tools,omitzero"`              // function declarations
	GenerationConfig  *wireGenerationConfig `json:"generation_config,omitzero"`  // model controls
	ResponseFormat    jsontext.Value        `json:"response_format,omitzero"`    // text, JSON, or image output
	SafetySettings    jsontext.Value        `json:"safety_settings,omitzero"`    // client value
	PromptCacheKey    string                `json:"prompt_cache_key,omitzero"`   // cache routing key
	CacheControl      wireCacheControl      `json:"cache_control"`               // always off
	Stream            bool                  `json:"stream,omitzero"`             // deliver stream events
	Store             bool                  `json:"store"`                       // always false
}

// wireCacheControl selects the cache mode of one request.
type wireCacheControl struct {
	Mode string `json:"mode"` // "off" still allows cache reads
}

// EncodeRequest writes req for the Interactions endpoint. It fails on content
// that only another protocol could have produced.
// @project-doc docs/interfaces/gemini_upstream.md#gemini_interactions_review
func EncodeRequest(req *ir.Request, dialect ir.Dialect) ([]byte, []ir.Loss, error) {
	if req == nil {
		return nil, nil, errors.New("encode interactions request: nil request")
	}
	out := wireRequestWrite{
		Model:          req.Model,
		SafetySettings: retained(req.Extra, extraSafetySettings),
		PromptCacheKey: req.CacheKey,
		CacheControl:   wireCacheControl{Mode: "off"},
		Stream:         req.Stream,
	}
	var system []string
	for _, part := range req.System {
		system = append(system, part.Text)
	}
	out.SystemInstruction = strings.Join(system, "\n\n")
	for i, message := range req.Messages {
		steps, err := encodeMessage(message)
		if err != nil {
			return nil, nil, fmt.Errorf("encode interactions request: messages[%d]: %w", i, err)
		}
		out.Input = append(out.Input, steps...)
	}
	for _, tool := range req.Tools {
		if tool.Kind != ir.ToolFunction {
			return nil, nil, fmt.Errorf("encode interactions request: unsupported %s tool", tool.Kind)
		}
		encoded := wireTool{Type: "function", Name: tool.Name, Description: tool.Description, Parameters: tool.InputSchema}
		if raw := retained(tool.Extra, extraShortDescription); len(raw) > 0 {
			if err := unmarshal(raw, &encoded.ShortDescription); err != nil {
				return nil, nil, err
			}
		}
		out.Tools = append(out.Tools, encoded)
	}
	var losses []ir.Loss
	config, err := encodeGenerationConfig(req, dialect, &losses)
	if err != nil {
		return nil, nil, err
	}
	out.GenerationConfig = config
	if out.ResponseFormat, err = encodeResponseFormat(req); err != nil {
		return nil, nil, err
	}
	body, err := marshal(out)
	return body, losses, err
}

// EncodeRequest writes req for the shared conversion pipeline.
func (Codec) EncodeRequest(req *ir.Request, dialect ir.Dialect) ([]byte, []ir.Loss, error) {
	return EncodeRequest(req, dialect)
}

// encodeMessage restores the steps of one message.
func encodeMessage(message ir.Message) ([]wireStep, error) {
	switch message.Role {
	case ir.RoleUser:
		return contentStep(stepUserInput, message.Parts)
	case ir.RoleDeveloper, ir.RoleSystem:
		return contentStep(stepSystemInput, message.Parts)
	}
	var steps []wireStep
	for _, part := range message.Parts {
		switch part.Kind {
		case ir.PartToolResult:
			step, err := encodeFunctionResult(part)
			if err != nil {
				return nil, err
			}
			steps = append(steps, step)
		case ir.PartText, ir.PartMedia, ir.PartReasoning, ir.PartToolCall:
			step, err := encodeOutputStep(part)
			if err != nil {
				return nil, err
			}
			// The blocks of one answer stay together in one step.
			if last := len(steps) - 1; last >= 0 && step.Type == stepModelOutput && steps[last].Type == stepModelOutput {
				steps[last].Content = append(steps[last].Content, step.Content...)
				continue
			}
			steps = append(steps, step)
		default:
			return nil, fmt.Errorf("unsupported %s content", part.Kind)
		}
	}
	return steps, nil
}

func contentStep(kind string, parts []ir.Part) ([]wireStep, error) {
	step := wireStep{Type: kind, Content: []jsontext.Value{}}
	for _, part := range parts {
		block, err := encodeContent(part)
		if err != nil {
			return nil, err
		}
		step.Content = append(step.Content, block)
	}
	return []wireStep{step}, nil
}

// encodeContent writes a text or inline image block.
func encodeContent(part ir.Part) (jsontext.Value, error) {
	annotations := retained(part.Extra, extraAnnotations)
	switch {
	case part.Kind == ir.PartText:
		return marshal(wireText{Type: contentText, Text: part.Text, Annotations: annotations})
	case part.Kind == ir.PartMedia && part.Media.Type == ir.MediaImage && part.Media.Source == ir.MediaSourceBase64:
		return marshal(wireImage{
			Type:        contentImage,
			Data:        part.Media.Data,
			MIMEType:    part.Media.MIME,
			Resolution:  retained(part.Extra, extraResolution),
			Annotations: annotations,
		})
	default:
		return nil, fmt.Errorf("unsupported %s content", part.Kind)
	}
}

// encodeOutputStep writes model content, reasoning, or a function call as one step.
func encodeOutputStep(part ir.Part) (wireStep, error) {
	switch part.Kind {
	case ir.PartReasoning:
		step := wireStep{Type: stepThought}
		if part.Reasoning == nil {
			return step, nil
		}
		step.Signature = tokenData(part.Reasoning.Token)
		if raw := retained(part.Extra, extraSummary); len(raw) > 0 {
			return step, unmarshal(raw, &step.Summary)
		}
		for _, segment := range part.Reasoning.Segments {
			block, err := textBlock(segment)
			if err != nil {
				return wireStep{}, err
			}
			step.Summary = append(step.Summary, block)
		}
		return step, nil
	case ir.PartToolCall:
		arguments := jsontext.Value(part.Call.Arguments)
		if isNull(arguments) {
			arguments = jsontext.Value(emptyArgument)
		}
		return wireStep{
			Type:      stepFunctionCall,
			ID:        part.Call.CallID,
			Name:      part.Call.Tool.Name,
			Arguments: arguments,
			Signature: tokenData(part.Call.Token),
		}, nil
	default:
		block, err := encodeContent(part)
		return wireStep{Type: stepModelOutput, Content: []jsontext.Value{block}}, err
	}
}

func encodeFunctionResult(part ir.Part) (wireStep, error) {
	step := wireStep{
		Type:    stepFunctionResult,
		CallID:  part.Result.CallID,
		Name:    part.Result.Tool.Name,
		IsError: part.Result.IsError,
		Result:  retained(part.Extra, extraResult),
	}
	if len(step.Result) > 0 {
		return step, nil
	}
	content := []jsontext.Value{}
	for _, child := range part.Result.Content {
		block, err := encodeContent(child)
		if err != nil {
			return wireStep{}, fmt.Errorf("function result: %w", err)
		}
		content = append(content, block)
	}
	raw, err := marshal(content)
	step.Result = raw
	return step, err
}

// encodeGenerationConfig writes model controls, leaving out the sampling
// parameters that the selected model does not accept.
func encodeGenerationConfig(req *ir.Request, dialect ir.Dialect, losses *[]ir.Loss) (*wireGenerationConfig, error) {
	out := wireGenerationConfig{
		Temperature:     req.Sampling.Temperature,
		TopP:            req.Sampling.TopP,
		Seed:            req.Sampling.Seed,
		MaxOutputTokens: req.MaxOutputTokens,
		StopSequences:   req.Stop,
		StreamArguments: retained(req.Extra, extraStreamArguments),
		ImageConfig:     retained(req.Extra, extraImageConfig),
	}
	drop := func(kind ir.LossKind, path string) { *losses = append(*losses, ir.Loss{Kind: kind, Path: path}) }
	if dialect.DropTemperature && out.Temperature != nil {
		out.Temperature = nil
		drop(ir.LossSamplingDropped, "sampling.temperature")
	}
	if dialect.DropTopP && out.TopP != nil {
		out.TopP = nil
		drop(ir.LossSamplingDropped, "sampling.top_p")
	}
	if dialect.OmitStopSequences && len(out.StopSequences) > 0 {
		out.StopSequences = nil
		drop(ir.LossStopDropped, "stop")
	}
	if raw := retained(req.Extra, extraThinkingSummaries); len(raw) > 0 {
		if err := unmarshal(raw, &out.ThinkingSummaries); err != nil {
			return nil, err
		}
	}
	if req.Reasoning != nil {
		if !dialect.StripEffort {
			out.ThinkingLevel = req.Reasoning.Effort
		}
		if req.Reasoning.Summary != "" {
			out.ThinkingSummaries = "auto"
		}
	}
	choice, err := encodeToolChoice(req.ToolChoice)
	if err != nil {
		return nil, err
	}
	out.ToolChoice = choice
	raw, err := marshal(out)
	if err != nil || string(raw) == "{}" {
		return nil, err
	}
	return &out, nil
}

func encodeToolChoice(choice *ir.ToolChoice) (jsontext.Value, error) {
	if choice == nil {
		return nil, nil
	}
	allowed := wireAllowedTools{}
	switch choice.Mode {
	case ir.ToolChoiceRequired:
		allowed.Mode = "any"
	case ir.ToolChoiceNone:
		allowed.Mode = "none"
	case ir.ToolChoiceAuto:
		allowed.Mode = "auto"
		if choice.Validated {
			allowed.Mode = "validated"
		}
	default:
		return nil, fmt.Errorf("encode interactions request: unsupported tool choice %q", choice.Mode)
	}
	if len(choice.AllowedTools) == 0 {
		return marshal(allowed.Mode)
	}
	for _, tool := range choice.AllowedTools {
		allowed.Tools = append(allowed.Tools, tool.Name)
	}
	return marshal(wireToolChoice{AllowedTools: allowed})
}

// encodeResponseFormat writes the requested formats, as a list when there are two.
func encodeResponseFormat(req *ir.Request) (jsontext.Value, error) {
	image := retained(req.Extra, extraImageFormat)
	if req.Output == nil {
		return image, nil
	}
	format := wireFormat{Type: contentText, MIMEType: mimeText}
	switch req.Output.Kind {
	case "json_schema":
		format.MIMEType, format.Schema = mimeJSON, req.Output.Schema
	case "json_object":
		format.MIMEType = mimeJSON
	}
	text, err := marshal(format)
	if err != nil || image == nil {
		return text, err
	}
	return marshal([]jsontext.Value{text, image})
}

func tokenData(token *ir.ReplayToken) string {
	if token == nil {
		return ""
	}
	return token.Data
}

// retained returns a member kept from the decoded request, or nil. The borrowed
// request stays unchanged.
func retained(extra ir.Extra, name string) jsontext.Value {
	extra = extra.Clone()
	raw, _ := extra.Take(name)
	return raw
}
