package gemini

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCleanJSONSchema_ExpandsRefsMergesCompositionsAndMigratesConstraints
// builds a composite object schema with $defs/$ref, allOf, anyOf, nullable type
// unions, non-string enums, and string constraints. CleanJSONSchema must inline
// definitions, keep only whitelisted keys with constraint hints, coerce enums
// to strings, and remain idempotent on a second pass.
func TestCleanJSONSchema_ExpandsRefsMergesCompositionsAndMigratesConstraints(t *testing.T) {
	require.Nil(t, CleanJSONSchema(nil))

	schema := map[string]any{
		"type": "object",
		"$defs": map[string]any{
			"Target": map[string]any{
				"type":      "string",
				"minLength": 2,
				"pattern":   "^[a-z]+$",
			},
		},
		"allOf": []any{
			map[string]any{
				"properties": map[string]any{
					"target": map[string]any{
						"$ref":        "#/$defs/Target",
						"description": "Path slug",
					},
				},
				"required": []any{"target", "missing_prop"},
			},
		},
		"properties": map[string]any{
			"mode": map[string]any{
				"type": []any{"null", "INTEGER"},
				"enum": []any{1, 2, nil},
			},
			"payload": map[string]any{
				"anyOf": []any{
					map[string]any{"type": "null"},
					map[string]any{
						"type": "object",
						"properties": map[string]any{
							"flag": map[string]any{"type": "boolean"},
						},
					},
				},
			},
		},
		"additionalProperties": false,
	}

	cleaned := CleanJSONSchema(schema)
	require.NotNil(t, cleaned)
	require.NotContains(t, cleaned, "$defs")
	require.NotContains(t, cleaned, "allOf")
	require.NotContains(t, cleaned, "additionalProperties")
	require.Equal(t, []any{"target"}, cleaned["required"])

	props, ok := cleaned["properties"].(map[string]any)
	require.True(t, ok)

	targetProp, ok := props["target"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "string", targetProp["type"])
	require.Equal(t, "Path slug [Constraint: minLen: 2, pattern: ^[a-z]+$]", targetProp["description"])
	require.NotContains(t, targetProp, "minLength")
	require.NotContains(t, targetProp, "$ref")

	modeProp, ok := props["mode"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "string", modeProp["type"])
	require.Equal(t, "(nullable)", modeProp["description"])
	require.Equal(t, []any{"1", "2", "null"}, modeProp["enum"])

	payloadProp, ok := props["payload"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "object", payloadProp["type"])
	payloadSubProps, ok := payloadProp["properties"].(map[string]any)
	require.True(t, ok)
	require.Contains(t, payloadSubProps, "flag")

	// Second pass must remain idempotent without duplicating constraint hints.
	again := CleanJSONSchema(cleaned)
	againProps, ok := again["properties"].(map[string]any)
	require.True(t, ok)
	againTarget, ok := againProps["target"].(map[string]any)
	require.True(t, ok)
	require.Equal(
		t,
		"Path slug [Constraint: minLen: 2, pattern: ^[a-z]+$]",
		againTarget["description"],
	)
}

// TestCleanJSONSchema_EmptyObjectInjectsReasonAndDeepCleanUndefinedStripsSentinel
// supplies an empty lowercase object schema and a tuple-typed array carrying
// literal "[undefined]" map entries. Cleanup must remove "[undefined]" keys,
// inject a required "reason" string property on the empty object, and select
// the object branch as the array item schema.
func TestCleanJSONSchema_EmptyObjectInjectsReasonAndDeepCleanUndefinedStripsSentinel(t *testing.T) {
	raw := map[string]any{
		"type":        "object",
		"description": "[undefined]",
		"properties":  map[string]any{},
	}
	DeepCleanUndefined(raw)
	require.NotContains(t, raw, "description")

	cleaned := CleanJSONSchema(raw)
	require.Equal(t, "object", cleaned["type"])
	require.Equal(t, []any{"reason"}, cleaned["required"])
	props, ok := cleaned["properties"].(map[string]any)
	require.True(t, ok)
	require.Contains(t, props, "reason")

	tupleArr := CleanJSONSchema(map[string]any{
		"type": "array",
		"items": []any{
			map[string]any{"type": "string"},
			map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "string", "unused": "[undefined]"},
				},
			},
		},
	})
	DeepCleanUndefined(tupleArr)
	itemSchema, ok := tupleArr["items"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "object", itemSchema["type"])
}

// TestCleanJSONSchema_BooleanAndEmptyEnumsPreservesValidWireTypes reproduces
// MCP tool schemas declaring boolean enum restrictions alongside empty enum
// arrays and empty-string enum elements. Boolean properties must retain type
// "boolean" with an idempotent description hint instead of string coercion, and
// empty enum elements or arrays must be omitted.
func TestCleanJSONSchema_BooleanAndEmptyEnumsPreservesValidWireTypes(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"allowAsync": map[string]any{
				"type":        "boolean",
				"description": "Allow asynchronous worktree creation.",
				"enum":        []any{true},
			},
			"nullableFlag": map[string]any{
				"type": []any{"null", "BOOLEAN"},
				"enum": []any{false, false},
			},
			"blankOnly": map[string]any{
				"type": "string",
				"enum": []any{""},
			},
			"emptyList": map[string]any{
				"type": "string",
				"enum": []any{},
			},
			"mixedStrings": map[string]any{
				"type": "string",
				"enum": []any{"", "fast", "accurate"},
			},
			"compoundEnum": map[string]any{
				"type": "string",
				"enum": []any{map[string]any{"nested": 1}},
			},
		},
	}

	cleaned := CleanJSONSchema(schema)
	props, ok := cleaned["properties"].(map[string]any)
	require.True(t, ok)

	allowAsync, ok := props["allowAsync"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "boolean", allowAsync["type"])
	require.NotContains(t, allowAsync, "enum")
	require.Equal(t, "Allow asynchronous worktree creation. [Constraint: enum: true]", allowAsync["description"])

	nullableFlag, ok := props["nullableFlag"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "boolean", nullableFlag["type"])
	require.NotContains(t, nullableFlag, "enum")
	require.Equal(t, "(nullable) [Constraint: enum: false]", nullableFlag["description"])

	blankOnly, ok := props["blankOnly"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "string", blankOnly["type"])
	require.NotContains(t, blankOnly, "enum")

	emptyList, ok := props["emptyList"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "string", emptyList["type"])
	require.NotContains(t, emptyList, "enum")

	mixedStrings, ok := props["mixedStrings"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "string", mixedStrings["type"])
	require.Equal(t, []any{"fast", "accurate"}, mixedStrings["enum"])

	compoundEnum, ok := props["compoundEnum"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "string", compoundEnum["type"])
	require.NotContains(t, compoundEnum, "enum")

	// Re-running CleanJSONSchema on the already normalized map must keep
	// boolean constraint hints and filtered enums unchanged.
	again := CleanJSONSchema(cleaned)
	againProps, ok := again["properties"].(map[string]any)
	require.True(t, ok)
	againAllowAsync, ok := againProps["allowAsync"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "Allow asynchronous worktree creation. [Constraint: enum: true]", againAllowAsync["description"])
}

// TestCleanJSONSchema_KeepsLiteralsTuplesAndContainers covers schema shapes that
// lost their choices or made v1internal reject the request: literal unions,
// tuples, items or enum on the wrong type, and nodes without a type.
func TestCleanJSONSchema_KeepsLiteralsTuplesAndContainers(t *testing.T) {
	clean := func(raw string) map[string]any {
		var schema map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &schema))
		return CleanJSONSchema(schema)
	}
	require.Equal(t, []any{"a", "b", "c"}, clean(`{"anyOf":[{"const":"a"},{"enum":["b","c"]},{"type":"null"}]}`)["enum"])
	// A free string next to a literal must stay free.
	require.NotContains(t, clean(`{"anyOf":[{"const":"auto","type":"string"},{"type":"string"}]}`), "enum")
	require.Equal(t, []any{"x"}, clean(`{"type":"string","enum":["x","y"],"const":"x"}`)["enum"])

	tuple := clean(`{"type":"array","prefixItems":[{"type":"number"},{"type":"number"}]}`)
	require.NotContains(t, tuple, "prefixItems")
	require.Equal(t, "number", tuple["items"].(map[string]any)["type"])
	require.Equal(t, "string", clean(`{"type":"array"}`)["items"].(map[string]any)["type"])
	require.Equal(t, "string", clean(`{"type":"array","items":{}}`)["items"].(map[string]any)["type"])
	require.NotContains(t, clean(`{"type":"string","items":{"type":"string"}}`), "items")
	require.NotContains(t, clean(`{"type":"array","items":{"type":"string"},"enum":["x"]}`), "enum")
	require.Equal(t, "array", clean(`{"items":{"type":"string"}}`)["type"])
	require.Equal(t, "string", clean(`{"enum":["x"]}`)["type"])

	// true means any value; Gemini accepts no boolean in place of a schema.
	anyValue := clean(`{"type":"object","properties":{"v":true,"list":{"type":"array","items":true}}}`)["properties"].(map[string]any)
	require.IsType(t, map[string]any{}, anyValue["v"])
	require.IsType(t, map[string]any{}, anyValue["list"].(map[string]any)["items"])
}
