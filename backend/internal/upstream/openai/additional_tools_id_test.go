package openai

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// TestCompactAdditionalToolsIDs shortens Codex's UUID ids with their references
// and leaves every other id alone, in encoded and decoded requests.
func TestCompactAdditionalToolsIDs(t *testing.T) {
	const id, compact = "at_0190a5e4-1234-7abc-8def-0123456789ab", "at_0190a5e412347abc8def0123456789ab"
	body := []byte(`{"input":[{"type":"additional_tools","id":"` + id + `","tools":[]},{"type":"item_reference","id":"` + id + `"},{"type":"additional_tools","id":"at_custom","tools":[]},{"type":"message","id":"` + id + `","role":"user","content":"x"}]}`)
	out, changed, err := CompactAdditionalToolsIDsBody(body)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, `["`+compact+`","`+compact+`","at_custom","`+id+`"]`, gjson.GetBytes(out, "input.#.id").Raw)

	_, changed, err = CompactAdditionalToolsIDsBody(out)
	require.NoError(t, err)
	require.False(t, changed)

	filtered := FilterCodexInputWithOptions([]any{
		map[string]any{"type": "additional_tools", "id": id, "tools": []any{}},
		map[string]any{"type": "item_reference", "id": id},
	}, CodexInputFilterOptions{PreserveReferences: true})
	for _, raw := range filtered {
		item, _ := raw.(map[string]any)
		require.Equal(t, compact, item["id"])
	}
	filtered = FilterCodexInputWithOptions([]any{map[string]any{"type": "additional_tools", "id": id, "tools": []any{}}}, CodexInputFilterOptions{})
	item, _ := filtered[0].(map[string]any)
	require.Equal(t, compact, item["id"], "the declaration id is not stored history")
}
