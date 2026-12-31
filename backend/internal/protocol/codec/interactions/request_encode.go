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
	ResponseFormat    *wireFormat           `json:"response_format,omitzero"`    // text or JSON output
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
	out.ResponseFormat = encodeResponseFormat(req.Output)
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
		return textStep(stepUserInput, message.Parts)
	case ir.RoleDeveloper, ir.RoleSystem:
		return textStep(stepSystemInput, message.Parts)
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
		case ir.PartText:
			// Text blocks of one answer stay together in one step.
			if last := len(steps) - 1; last >= 0 && steps[last].Type == stepModelOutput {
				steps[last].Content = append(steps[last].Content, encodeText(part))
				continue
			}
			steps = append(steps, encodeOutputStep(part))
		case ir.PartReasoning, ir.PartToolCall:
			steps = append(steps, encodeOutputStep(part))
		default:
			return nil, fmt.Errorf("unsupported %s content", part.Kind)
		}
	}
	return steps, nil
}

func textStep(kind string, parts []ir.Part) ([]wireStep, error) {
	step := wireStep{Type: kind, Content: []wireText{}}
	for _, part := range parts {
		if part.Kind != ir.PartText {
			return nil, fmt.Errorf("unsupported %s content", part.Kind)
		}
		step.Content = append(step.Content, encodeText(part))
	}
	return []wireStep{step}, nil
}

func encodeText(part ir.Part) wireText {
	return wireText{Type: contentText, Text: part.Text, Annotations: retained(part.Extra, extraAnnotations)}
}

// encodeOutputStep writes text, reasoning, or a function call as one step.
func encodeOutputStep(part ir.Part) wireStep {
	switch part.Kind {
	case ir.PartReasoning:
		step := wireStep{Type: stepThought}
		if part.Reasoning != nil {
			for _, segment := range part.Reasoning.Segments {
				step.Summary = append(step.Summary, textBlock(segment))
			}
			step.Signature = tokenData(part.Reasoning.Token)
		}
		return step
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
		}
	default:
		return wireStep{Type: stepModelOutput, Content: []wireText{encodeText(part)}}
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
	content := []wireText{}
	for _, child := range part.Result.Content {
		if child.Kind != ir.PartText {
			return wireStep{}, fmt.Errorf("unsupported %s in a function result", child.Kind)
		}
		content = append(content, encodeText(child))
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

func encodeResponseFormat(output *ir.OutputFormat) *wireFormat {
	if output == nil {
		return nil
	}
	switch output.Kind {
	case "json_schema":
		return &wireFormat{Type: contentText, MIMEType: mimeJSON, Schema: output.Schema}
	case "json_object":
		return &wireFormat{Type: contentText, MIMEType: mimeJSON}
	default:
		return &wireFormat{Type: contentText, MIMEType: mimeText}
	}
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
