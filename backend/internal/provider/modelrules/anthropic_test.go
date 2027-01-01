package modelrules

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestClaudeRequestLimits checks which Claude models refuse forced tools and a
// final assistant message, across the spellings used by providers.
func TestClaudeRequestLimits(t *testing.T) {
	for model, want := range map[string]struct{ forced, prefill bool }{
		"claude-opus-4-5-20251101":            {false, false},
		"claude-sonnet-4-5":                   {false, false},
		"claude-opus-4-6":                     {false, true},
		"claude-sonnet-4.6":                   {false, true},
		"claude-opus-5":                       {false, true},
		"claude-sonnet-5-5":                   {true, true},
		"claude-opus-5.6-high":                {true, true},
		"us.anthropic.claude-sonnet-5-5-v1:0": {true, true},
		"anthropic/claude-opus-5-5":           {true, true},
		"claude-haiku-4-5-20251001":           {false, false},
		"claude-haiku-5-5":                    {false, true},
		"claude-fable-5-2":                    {true, true},
		"claude-mythos-5-1":                   {true, true},
		"claude-3-5-sonnet-20241022":          {false, false},
		"gpt-5.5":                             {false, false},
		"claude-sonnet-4-20250514":            {false, false},
	} {
		require.Equal(t, want.forced, ClaudeRejectsForcedTools(model), model)
		require.Equal(t, want.prefill, ClaudeRejectsPrefill(model), model)
	}
}

// TestClaudeThinkingDefaults checks which Claude models think without being
// asked and which ones return thinking text only on request.
func TestClaudeThinkingDefaults(t *testing.T) {
	for model, want := range map[string]struct{ thinks, hidden bool }{
		"claude-haiku-4-5-20251001":         {false, false},
		"claude-opus-4-6":                   {false, false},
		"claude-sonnet-4.6":                 {false, false},
		"claude-opus-4-7":                   {false, true},
		"us.anthropic.claude-opus-4-8-v1:0": {false, true},
		"claude-sonnet-5":                   {true, true},
		"anthropic/claude-opus-5-5":         {true, true},
		"claude-opus-5-6":                   {true, true},
		"claude-sonnet-5-6":                 {true, true},
		"claude-haiku-5-5":                  {true, true},
		"claude-fable-5-2":                  {true, true},
		"claude-mythos-5-1":                 {true, true},
		"kimi-k2-thinking":                  {false, false},
		"claude-3-7-sonnet-20250219":        {false, false},
	} {
		require.Equal(t, want.thinks, ClaudeThinksByDefault(model), model)
		require.Equal(t, want.hidden, ClaudeHidesThinking(model), model)
	}
}
