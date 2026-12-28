package openai

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

func TestDropPlaceholderTools(t *testing.T) {
	const real = `{"type":"function","name":"f"}`
	for body, want := range map[string]string{
		`{"tools":[null,` + real + `,{"type":null},{"type":" "},{"type":"None"}],"tool_choice":"none"}`: `{"tools":[` + real + `],"tool_choice":"none"}`,
		`{"tools":[{"type":""}]}`:                  `{"tools":[]}`,
		`{"tools":[ ` + real + ` , {"name":"g"}]}`: `{"tools":[ ` + real + ` , {"name":"g"}]}`,
		`{"tools":null}`:                           `{"tools":null}`,
	} {
		got, changed, err := DropPlaceholderTools([]byte(body))
		require.NoError(t, err)
		require.Equal(t, want, string(got))
		require.Equal(t, body != want, changed)

		var decoded map[string]any
		require.NoError(t, wirejson.DecodeUseNumber([]byte(body), &decoded))
		require.Equal(t, changed, NormalizeCodexTools(decoded))
		encoded, err := wirejson.Marshal(decoded)
		require.NoError(t, err)
		require.JSONEq(t, want, string(encoded))
	}
}
