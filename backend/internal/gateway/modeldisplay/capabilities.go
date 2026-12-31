package modeldisplay

// capabilities.go defines the limits and features published in model lists, so
// clients can size requests and offer thinking controls without a table of their
// own. An absent field means the value is unknown.
//
// Anthropic also defines a capabilities object whose keys must all be present.
// The catalogue does not know every one of them, so the list never uses that name.

// Capabilities is the part of a model entry shared by the OpenAI, Anthropic and
// xAI list shapes. Limits appear under the names each client family reads.
type Capabilities struct {
	ContextLength    *int       `json:"context_length,omitempty"`    // input and output tokens together
	MaxInputTokens   *int       `json:"max_input_tokens,omitempty"`  // Anthropic name for the largest input
	MaxOutputTokens  *int       `json:"max_output_tokens,omitempty"` // largest output
	MaxTokens        *int       `json:"max_tokens,omitempty"`        // Anthropic name for the largest output
	InputModalities  []string   `json:"input_modalities,omitempty"`  // accepted content kinds
	OutputModalities []string   `json:"output_modalities,omitempty"` // produced content kinds
	ToolCall         *bool      `json:"tool_call,omitempty"`         // whether the model calls tools
	Reasoning        *Reasoning `json:"reasoning,omitempty"`         // thinking support; absent when unknown
}

// Reasoning describes the thinking controls of one model.
type Reasoning struct {
	Supported    bool         `json:"supported"`                // whether the model can think
	Efforts      []string     `json:"efforts,omitempty"`        // accepted effort names
	BudgetTokens *BudgetRange `json:"budget_tokens,omitempty"`  // accepted budgets when the model takes one
	Default      *string      `json:"default_effort,omitempty"` // effort used when the request names none
	CanDisable   bool         `json:"can_disable,omitempty"`    // whether a request can turn thinking off
}

// BudgetRange bounds a thinking token budget. A missing end is unknown.
type BudgetRange struct {
	Min *int `json:"min,omitempty"` // smallest accepted budget
	Max *int `json:"max,omitempty"` // largest accepted budget
}
