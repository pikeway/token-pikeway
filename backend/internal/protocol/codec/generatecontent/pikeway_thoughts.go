package generatecontent

import (
	"encoding/json/jsontext"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// pikeway_thoughts.go omits only automatically requested Gemini thought summaries.

func pikewayThoughtsConfig(raw jsontext.Value, reasoning *ir.ReasoningConfig, dialect ir.Dialect) jsontext.Value {
	if len(raw) == 0 || !dialect.Pikeway.OmitAutomaticIncludeThoughts || reasoning != nil && reasoning.Summary != "" {
		return raw
	}
	var config wireThinkingConfig
	if err := unmarshalJSONObject(raw, &config); err != nil {
		return raw
	}
	// False is an explicit client or disabled-thinking choice, never an automatic summary request.
	if config.IncludeThoughts == nil || !*config.IncludeThoughts {
		return raw
	}
	config.IncludeThoughts = nil
	encoded, err := marshalDeterministic(config)
	if err != nil {
		return raw
	}
	return encoded
}
