package messages

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// tool_property_names_test.go covers schemas whose property names Claude refuses.

// TestEncodeRequestEmbedsRefusedPropertyNames keeps a tool usable when a property
// name breaks Claude's pattern, and leaves accepted schemas and data alone.
func TestEncodeRequestEmbedsRefusedPropertyNames(t *testing.T) {
	encode := func(schema string) (gjson.Result, []ir.Loss) {
		strict := true
		body, losses, err := EncodeRequest(&ir.Request{
			Model:    "claude-sonnet-4-5",
			Messages: []ir.Message{{Role: ir.RoleUser, Parts: []ir.Part{{Kind: ir.PartText, Text: "hi"}}}},
			Tools:    []ir.Tool{{Kind: ir.ToolFunction, Name: "f", Description: "List.", InputSchema: jsontext.Value(schema), Strict: &strict}},
		}, ir.Dialect{})
		require.NoError(t, err)
		return gjson.GetBytes(body, "tools.0"), losses
	}

	for _, schema := range []string{
		`{"type":"object","properties":{"not[labels]":{"type":"string"}}}`,
		`{"type":"object","properties":{"a":{"type":"array","items":{"properties":{"é":{}}}}}}`,
		`{"type":"object","anyOf":[{"properties":{"":{}}}]}`,
		`{"type":"object","$defs":{"any name":{"properties":{"a b":{}}}}}`,
	} {
		tool, losses := encode(schema)
		require.JSONEq(t, `{"type":"object"}`, tool.Get("input_schema").Raw, schema)
		require.Equal(t, "List.\n\n"+embeddedSchemaIntro+schema, tool.Get("description").String())
		require.False(t, tool.Get("strict").Exists())
		require.Contains(t, losses, ir.Loss{Kind: ir.LossSchemaApproximated, Path: "tools[0].input_schema", Detail: "property_names"})
	}
	for _, schema := range []string{
		`{"type":"object","properties":{"a.b-c_1":{"type":"string"}}}`,
		`{"type":"object","properties":{"a":{"default":{"properties":{"x y":1}}}},"$defs":{"any name":{}}}`,
	} {
		tool, losses := encode(schema)
		require.JSONEq(t, schema, tool.Get("input_schema").Raw)
		require.Equal(t, "List.", tool.Get("description").String())
		require.True(t, tool.Get("strict").Bool())
		require.NotContains(t, losses, ir.Loss{Kind: ir.LossSchemaApproximated, Path: "tools[0].input_schema", Detail: "property_names"})
	}
}
