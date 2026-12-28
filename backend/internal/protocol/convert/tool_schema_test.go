package convert

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// TestFlattenRootUnions checks the merged properties and required names of each
// root union keyword, including reference branches and non-object branches.
func TestFlattenRootUnions(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"oneOf keeps shared required names and both declarations": {
			`{"oneOf":[{"type":"object","properties":{"mode":{"const":"a"},"id":{"type":"string"}},"required":["mode","id"]},
				{"type":"object","properties":{"mode":{"const":"b"},"n":{"type":"integer"}},"required":["mode"]}]}`,
			`{"type":"object","properties":{"mode":{"anyOf":[{"const":"a"},{"const":"b"}]},"id":{"type":"string"},"n":{"type":"integer"}},"required":["mode"]}`,
		},
		"allOf requires every name and keeps root members": {
			`{"type":"object","description":"d","properties":{"r":{"type":"string"}},"required":["r"],"allOf":[{"properties":{"a":{}},"required":["a"]},{"required":["b"]}]}`,
			`{"type":"object","description":"d","properties":{"r":{"type":"string"},"a":{}},"required":["a","b","r"]}`,
		},
		"references resolve and null never applies": {
			`{"anyOf":[{"$ref":"#/$defs/A"},{"type":"null"}],"$defs":{"A":{"type":"object","properties":{"x":{"type":"string"}},"required":["x"]}}}`,
			`{"type":"object","properties":{"x":{"type":"string"}},"required":["x"],"$defs":{"A":{"type":"object","properties":{"x":{"type":"string"}},"required":["x"]}}}`,
		},
		"nested root unions fold and required alternatives relax": {
			`{"type":"object","properties":{"a":{},"b":{}},"anyOf":[{"required":["a"]},{"oneOf":[{"required":["b"]}]}]}`,
			`{"type":"object","properties":{"a":{},"b":{}}}`,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			out, ok := flattenRootUnions([]byte(tc.in))
			require.True(t, ok)
			require.JSONEq(t, tc.want, string(out))
		})
	}
	_, ok := flattenRootUnions([]byte(`{"type":"object","properties":{"a":{"oneOf":[{"type":"string"}]}}}`))
	require.False(t, ok)
	_, ok = flattenRootUnions([]byte(`{"oneOf":[{"$ref":"#/$defs/A"}],"$defs":{"A":{"oneOf":[{"$ref":"#/$defs/A"}]}}}`))
	require.True(t, ok)
}

// TestRootUnionToolSchemaReachesAnthropicAsObject converts a Responses request
// whose tool declares a root oneOf and expects an object schema upstream.
func TestRootUnionToolSchemaReachesAnthropicAsObject(t *testing.T) {
	x, err := NewExchange([]byte(`{"model":"m","input":"hi","tools":[{"type":"function","name":"automation_update","parameters":{"oneOf":[{"type":"object","properties":{"a":{"type":"string"}}},{"type":"object","properties":{"b":{"type":"string"}}}]}}]}`),
		Options{Route: Route{Client: protocol.ProtocolOpenAIResponses, Upstream: protocol.ProtocolAnthropicMessages, Dialect: ir.Dialect{Tools: ir.ToolSupportFunction}}})
	require.NoError(t, err)
	body, err := x.UpstreamRequest()
	require.NoError(t, err)
	schema := gjson.GetBytes(body, "tools.0.input_schema")
	require.Equal(t, "object", schema.Get("type").String())
	require.False(t, schema.Get("oneOf").Exists())
	require.True(t, schema.Get("properties.a").Exists() && schema.Get("properties.b").Exists())
}
