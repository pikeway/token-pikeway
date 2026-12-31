package convert

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

func TestStandardizeGeminiSchema(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"nested schemas": {
			in:   `{"type":"OBJECT","properties":{"a":{"type":"ARRAY","items":{"type":"INTEGER","maximum":9007199254740993}},"b":{"anyOf":[{"type":"STRING"},{"type":"NULL"}]}},"required":["a"]}`,
			want: `{"type":"object","properties":{"a":{"type":"array","items":{"type":"integer","maximum":9007199254740993}},"b":{"anyOf":[{"type":"string"},{"type":"null"}]}},"required":["a"]}`,
		},
		"values that look like types": {
			in:   `{"type":"OBJECT","properties":{"type":{"type":"STRING","enum":["OBJECT","STRING"],"default":"OBJECT"}}}`,
			want: `{"type":"object","properties":{"type":{"type":"string","enum":["OBJECT","STRING"],"default":"OBJECT"}}}`,
		},
		"limits as strings": {
			in:   `{"type":"ARRAY","minItems":"1","maxItems":9,"items":{"type":"STRING","minLength":"0","maxLength":"9223372036854775807","minimum":"x"}}`,
			want: `{"type":"array","minItems":1,"maxItems":9,"items":{"type":"string","minLength":0,"maxLength":9223372036854775807,"minimum":"x"}}`,
		},
		"type list":        {in: `{"type":["STRING","NULL"]}`, want: `{"type":["string","null"]}`},
		"unspecified type": {in: `{"type":"TYPE_UNSPECIFIED","description":"any"}`, want: `{"description":"any"}`},
	} {
		t.Run(name, func(t *testing.T) {
			out, changed := standardizeGeminiSchema(json.RawMessage(tc.in))
			require.True(t, changed)
			require.JSONEq(t, tc.want, string(out))
		})
	}
	for _, unchanged := range []string{`{"type":"object","properties":{"a":{"type":"string"}}}`, `{"type":"CUSTOM"}`, `{"maxItems":"many"}`, `true`, `null`, ``} {
		out, changed := standardizeGeminiSchema(json.RawMessage(unchanged))
		require.False(t, changed, unchanged)
		require.Equal(t, unchanged, string(out))
	}
}

// TestStandardizeGeminiSchemas_Routes rewrites tool and output schemas when a
// request leaves Gemini and keeps the client's spelling when it does not.
func TestStandardizeGeminiSchemas_Routes(t *testing.T) {
	body := []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],
		"tools":[{"functionDeclarations":[{"name":"Read","parameters":{"type":"OBJECT","properties":{"path":{"type":"STRING"}}}}]}],
		"generationConfig":{"responseMimeType":"application/json","responseSchema":{"type":"OBJECT","properties":{"ok":{"type":"BOOLEAN"}}}}}`)
	convertTo := func(t *testing.T, upstream protocol.ProtocolID) ([]byte, []ir.Loss) {
		exchange, err := NewExchange(body, Options{Route: Route{Client: protocol.ProtocolGeminiGenerateContent, Upstream: upstream}, ClientModel: "m"})
		require.NoError(t, err)
		out, err := exchange.UpstreamRequest()
		require.NoError(t, err)
		return out, exchange.Losses()
	}

	out, losses := convertTo(t, protocol.ProtocolOpenAIResponses)
	require.JSONEq(t, `{"type":"object","properties":{"path":{"type":"string"}}}`, gjson.GetBytes(out, "tools.0.parameters").Raw)
	require.JSONEq(t, `{"type":"object","properties":{"ok":{"type":"boolean"}}}`, gjson.GetBytes(out, "text.format.schema").Raw)
	require.Contains(t, losses, ir.Loss{Kind: ir.LossSchemaApproximated, Path: "tools[0]", Detail: "json_schema"})
	require.Contains(t, losses, ir.Loss{Kind: ir.LossSchemaApproximated, Path: "output.schema", Detail: "json_schema"})

	out, losses = convertTo(t, protocol.ProtocolGeminiGenerateContent)
	require.Equal(t, "OBJECT", gjson.GetBytes(out, "tools.0.functionDeclarations.0.parameters.type").String())
	require.Equal(t, "OBJECT", gjson.GetBytes(out, "generationConfig.responseSchema.type").String())
	require.Empty(t, losses)
}
