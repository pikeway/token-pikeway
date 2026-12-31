package convert

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// thinking_config_test.go checks how conflicting thinking controls resolve to
// one intent and which intents a target refuses.

// TestNormalizeThinking covers every control and the rule that an off switch wins.
func TestNormalizeThinking(t *testing.T) {
	budget := func(n int64) *int64 { return &n }
	for name, tc := range map[string]struct {
		rc      *ir.ReasoningConfig
		dialect ir.Dialect
		want    ThinkingConfig
	}{
		"absent":                    {nil, ir.Dialect{}, ThinkingConfig{}},
		"summary only":              {&ir.ReasoningConfig{Summary: "auto"}, ir.Dialect{}, ThinkingConfig{}},
		"effort none":               {&ir.ReasoningConfig{Effort: " None "}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeNone}},
		"none beats enabled":        {&ir.ReasoningConfig{Mode: "enabled", BudgetTokens: budget(10240), Effort: "none"}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeNone}},
		"none beats adaptive":       {&ir.ReasoningConfig{Mode: "adaptive", Effort: "none"}, ir.Dialect{StripEffort: true}, ThinkingConfig{Mode: ThinkingModeNone}},
		"disabled beats effort":     {&ir.ReasoningConfig{Mode: "disabled", Effort: "high"}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeNone}},
		"zero budget beats enabled": {&ir.ReasoningConfig{Mode: "enabled", BudgetTokens: budget(0)}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeNone}},
		"budget keeps level":        {&ir.ReasoningConfig{BudgetTokens: budget(4096), Effort: "high"}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeBudget, Budget: 4096, Level: "high"}},
		"dynamic budget":            {&ir.ReasoningConfig{BudgetTokens: budget(-1)}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeAuto}},
		"enabled alone":             {&ir.ReasoningConfig{Mode: "enabled"}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeAuto}},
		"level spelling":            {&ir.ReasoningConfig{Effort: "extra_high"}, ir.Dialect{}, ThinkingConfig{Mode: ThinkingModeLevel, Level: "xhigh"}},
		"stripped effort":           {&ir.ReasoningConfig{Effort: "high"}, ir.Dialect{StripEffort: true}, ThinkingConfig{}},
	} {
		require.Equal(t, tc.want, NormalizeThinking(tc.rc, tc.dialect), name)
	}
}

// TestApplyThinking checks that only models known not to think refuse thinking.
func TestApplyThinking(t *testing.T) {
	cannotThink := ir.Dialect{Reasoning: ir.ReasoningCapabilities{Supported: new(false)}}
	for _, mode := range []ThinkingMode{ThinkingModeAuto, ThinkingModeBudget, ThinkingModeLevel} {
		require.ErrorIs(t, ApplyThinking(ThinkingConfig{Mode: mode}, cannotThink), ErrThinkingUnsupported)
		require.NoError(t, ApplyThinking(ThinkingConfig{Mode: mode}, ir.Dialect{}))
	}
	for _, mode := range []ThinkingMode{ThinkingModeUnset, ThinkingModeNone} {
		require.NoError(t, ApplyThinking(ThinkingConfig{Mode: mode}, cannotThink))
	}
	require.ErrorContains(t, ApplyThinking(ThinkingConfig{Mode: ThinkingModeLevel, Level: "ultra"}, ir.Dialect{}), "not supported")
}
