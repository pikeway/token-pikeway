package httpapi

import (
	"cmp"

	"github.com/TokenFlux/TokenRouter/internal/gateway/modeldisplay"
	"github.com/TokenFlux/TokenRouter/internal/modelcatalog"
)

// models_capabilities.go projects the merged attributes of a listed route onto
// the capability fields of each list shape. Administrator overrides are already
// part of those attributes, and unknown ones are left out instead of guessed.

// listCapabilities returns the fields shared by the OpenAI, Anthropic and xAI
// shapes. The result shares memory with attrs and is only meant for encoding.
// @project-doc docs/interfaces/model_catalog_and_marketplace.md#model_list_capabilities
func listCapabilities(attrs modelcatalog.Attributes) modeldisplay.Capabilities {
	out := modeldisplay.Capabilities{
		ContextLength:   attrs.Context,
		MaxInputTokens:  cmp.Or(attrs.InputLimit, attrs.Context),
		MaxOutputTokens: attrs.OutputLimit,
		MaxTokens:       attrs.OutputLimit,
		ToolCall:        attrs.ToolCall,
		Reasoning:       listReasoning(attrs),
	}
	if attrs.InputModalities != nil {
		out.InputModalities = *attrs.InputModalities
	}
	if attrs.OutputModalities != nil {
		out.OutputModalities = *attrs.OutputModalities
	}
	return out
}

// listReasoning describes the thinking controls. It returns nil when support is
// unknown and no controls when the model cannot think.
func listReasoning(attrs modelcatalog.Attributes) *modeldisplay.Reasoning {
	if attrs.Reasoning == nil {
		return nil
	}
	if !*attrs.Reasoning {
		return &modeldisplay.Reasoning{Supported: false}
	}
	none := attrs.EffortSupport("none")
	out := &modeldisplay.Reasoning{
		Supported:  true,
		Efforts:    attrs.Efforts(),
		CanDisable: attrs.HasReasoningOption("toggle") || none != nil && *none,
	}
	// An override can narrow the efforts below the catalogue default, which then
	// must not be offered.
	if effort := attrs.DefaultEffort(); effort != "" {
		out.Default = &effort
	}
	if attrs.HasReasoningOption("budget_tokens") {
		minimum, maximum := attrs.ReasoningBudget()
		out.BudgetTokens = &modeldisplay.BudgetRange{Min: minimum, Max: maximum}
	}
	return out
}

// setGeminiCapabilities fills the limits Google defines for a model resource.
func setGeminiCapabilities(model *modeldisplay.GeminiModel, attrs modelcatalog.Attributes) {
	model.InputTokenLimit = cmp.Or(attrs.InputLimit, attrs.Context)
	model.OutputTokenLimit = attrs.OutputLimit
	model.Thinking = attrs.Reasoning
}
