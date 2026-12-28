package openai

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// TestEnsureWebSearchToolForHistory declares web search only for a history that
// contains a search and offers no search tool.
func TestEnsureWebSearchToolForHistory(t *testing.T) {
	const call = `{"type":"web_search_call","id":"ws_1","status":"completed"}`
	tests := map[string]struct {
		body   string
		lite   bool
		path   string // JSON path of the added tool, empty when unchanged
		choice string
	}{
		"no tools":       {`{"input":[` + call + `]}`, false, "tools.0", "none"},
		"other tools":    {`{"input":[` + call + `],"tools":[{"type":"function","name":"f"}],"tool_choice":"auto"}`, false, "tools.1", "auto"},
		"lite":           {`{"input":[` + call + `,{"type":"compaction_trigger"}]}`, true, "input.1.tools.0", "none"},
		"lite carrier":   {`{"input":[{"type":"additional_tools","tools":[{"type":"function","name":"f"}]},` + call + `]}`, true, "input.0.tools.1", ""},
		"offered":        {`{"input":[` + call + `],"tools":[{"type":"web_search_preview"}]}`, false, "", ""},
		"lite offered":   {`{"input":[{"type":"additional_tools","tools":[{"type":"web_search"}]},` + call + `]}`, true, "", ""},
		"text mentions":  {`{"input":[{"type":"message","role":"user","content":"web_search_call"}]}`, false, "", ""},
		"without search": {`{"input":[]}`, false, "", ""},
	}
	for name, tt := range tests {
		out, changed, err := EnsureWebSearchToolForHistoryBody([]byte(tt.body), tt.lite)
		require.NoError(t, err, name)
		require.Equal(t, tt.path != "", changed, name)
		if tt.path == "" {
			require.Equal(t, tt.body, string(out), name)
			continue
		}
		require.JSONEq(t, `{"type":"web_search","external_web_access":false}`, gjson.GetBytes(out, tt.path).Raw, name)
		require.Equal(t, tt.choice, gjson.GetBytes(out, "tool_choice").String(), name)
		if tt.lite {
			require.False(t, gjson.GetBytes(out, "tools").Exists(), name)
		}
	}
}
