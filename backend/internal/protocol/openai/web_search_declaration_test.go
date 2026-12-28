package openai

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestDeclaresWebSearch finds search tools at both places Codex puts them.
func TestDeclaresWebSearch(t *testing.T) {
	for body, want := range map[string]bool{
		`{"tools":[{"type":"function","name":"x"},{"type":"web_search"}]}`:                         true,
		`{"tools":[{"type":"web_search_preview"}]}`:                                                true,
		`{"input":[{"type":"additional_tools","tools":[{"type":"web_search"}]}]}`:                  true,
		`{"tools":[{"type":"function","name":"web_search"}],"input":[{"type":"web_search_call"}]}`: false,
		`{"input":"web_search"}`: false,
	} {
		require.Equal(t, want, DeclaresWebSearch([]byte(body)), body)
	}
}
