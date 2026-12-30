package generatecontent

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// pikeway_thoughts_test.go protects explicit Gemini summary choices and default compatibility.

func TestPikewayAutomaticThoughts(t *testing.T) {
	for _, omit := range []bool{false, true} {
		for _, summary := range []string{"", "auto", "detailed"} {
			body, _, err := EncodeRequest(&ir.Request{
				Messages:  []ir.Message{{Role: ir.RoleUser, Parts: []ir.Part{{Kind: ir.PartText, Text: "hi"}}}},
				Reasoning: &ir.ReasoningConfig{Mode: "enabled", Effort: "high", Summary: summary},
			}, ir.Dialect{SchemaDialect: ir.SchemaAntigravity, Pikeway: ir.PikewayCompatibility{OmitAutomaticIncludeThoughts: omit}})
			require.NoError(t, err)
			require.Equal(t, !omit || summary != "", gjson.GetBytes(body, "generationConfig.thinkingConfig.includeThoughts").Exists())
			require.Equal(t, "high", gjson.GetBytes(body, "generationConfig.thinkingConfig.thinkingLevel").String())
		}
	}
	for _, explicit := range []string{"true", "false"} {
		request, err := DecodeRequest([]byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"thinkingBudget":4096,"includeThoughts":` + explicit + `}}}`))
		require.NoError(t, err)
		body, _, err := EncodeRequest(request, ir.Dialect{SchemaDialect: ir.SchemaAntigravity, Pikeway: ir.PikewayCompatibility{OmitAutomaticIncludeThoughts: true}})
		require.NoError(t, err)
		require.Equal(t, explicit, gjson.GetBytes(body, "generationConfig.thinkingConfig.includeThoughts").Raw)
	}
}
