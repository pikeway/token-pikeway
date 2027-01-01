package generatecontent

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol/testkit"
)

// TestCleanGeminiSchemaPreservesUserPropertyNamesAndConvertsBounds verifies
// CleanGeminiSchema across Draft-2020-12 keywords, user properties named like
// forbidden keywords, type arrays, scalar/compound enums, and 64-bit integer
// exclusiveMinimum increments. Cleaned parameters must pass ValidateGeminiRequest.
func TestCleanGeminiSchemaPreservesUserPropertyNamesAndConvertsBounds(t *testing.T) {
	raw := jsontext.Value(`{
		"$schema": "https://json-schema.org/draft/2020-12/schema",
		"type": ["null", "object"],
		"additionalProperties": false,
		"properties": {
			"deprecated": {"type": "boolean", "deprecated": true},
			"minLength": {"type": "string", "minLength": 3},
			"count": {"type": "integer", "exclusiveMinimum": 9007199254740993},
			"bounded": {"type": "integer", "minimum": 10, "exclusiveMinimum": 5},
			"mode": {"type": "string", "enum": ["fast", 2, true, null]},
			"badEnum": {"type": "string", "enum": [{"nested": 1}]}
		},
		"required": ["deprecated", "count"]
	}`)

	cleaned, changed, err := CleanGeminiSchema(raw)
	require.NoError(t, err)
	require.True(t, changed)

	reqBody := []byte(`{"tools":[{"functionDeclarations":[{"name":"check_fn","parameters":` + string(cleaned) + `}]}],"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	violations := testkit.ValidateGeminiRequest(reqBody, testkit.RequestValidationOptions{})
	require.Empty(t, violations, "unexpected Gemini schema violations: %v", violations)

	s := string(cleaned)
	require.Contains(t, s, `"deprecated":{"type":"BOOLEAN"}`)
	require.Contains(t, s, `"minLength":{"type":"STRING"}`)
	require.Contains(t, s, `"count":{"minimum":9007199254740994,"type":"INTEGER"}`)
	require.Contains(t, s, `"bounded":{"minimum":10,"type":"INTEGER"}`)
	require.Contains(t, s, `"enum":["fast","2","true","null"]`)
	require.NotContains(t, s, `"nested"`)
}

// TestCleanAntigravitySchemaHandlesRefsCyclesUnionsAndUndefined exercises
// CleanAntigravitySchema on cyclic $defs/$ref graphs, allOf/anyOf merges,
// non-comparable required arrays, constraint hints, and [undefined] sentinels.
// Resulting schemas must pass strict antigravity-schema request validation and
// include the synthesized empty-object reason property.
func TestCleanAntigravitySchemaHandlesRefsCyclesUnionsAndUndefined(t *testing.T) {
	raw := jsontext.Value(`{
		"$defs": {
			"Node": {
				"type": "object",
				"properties": {
					"label": {"type": ["string", "null"], "minLength": 1, "pattern": "^[a-z]+$"},
					"next": {"$ref": "#/$defs/Node"}
				},
				"required": ["label", {"bad": 1}, {"bad": 1}]
			}
		},
		"allOf": [
			{"$ref": "#/$defs/Node"},
			{"properties": {"ghost": "[undefined]", "tags": {"type": "array", "items": [{"type": "integer"}, {"type": "object", "properties": {}}]}}}
		],
		"anyOf": [
			{"type": "null"},
			{"type": "object", "properties": {"rank": {"type": "integer", "enum": [1, 2]}}, "required": ["rank", ["uncomparable"], ["uncomparable"]]}
		]
	}`)

	cleaned, changed, err := CleanAntigravitySchema(raw)
	require.NoError(t, err)
	require.True(t, changed)

	reqBody := []byte(`{"tools":[{"functionDeclarations":[{"name":"ag_fn","parameters":` + string(cleaned) + `}]}],"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	violations := testkit.ValidateGeminiRequest(reqBody, testkit.RequestValidationOptions{
		DialectRules: []string{"antigravity-schema"},
	})
	require.Empty(t, violations, "unexpected Antigravity schema violations: %v", violations)

	s := string(cleaned)
	require.NotContains(t, s, "[undefined]")
	require.Contains(t, s, "[Constraint: minLen: 1, pattern: ^[a-z]+$]")
	require.Contains(t, s, "(nullable)")
	require.Contains(t, s, `"reason":{"description":"Reason for calling this tool","type":"string"}`)
	require.Contains(t, s, `"enum":["1","2"]`)
}

// TestCleanSchemasEmptyAndInvalidInputs feeds nil, JSON null, array, and scalar
// schema inputs into CleanGeminiSchema and CleanAntigravitySchema. Empty or null
// schemas must synthesize valid fallback objects, whereas non-object JSON tokens
// must return an error.
func TestCleanSchemasEmptyAndInvalidInputs(t *testing.T) {
	gemFallback, gemChanged, err := CleanGeminiSchema(nil)
	require.NoError(t, err)
	require.True(t, gemChanged)
	require.JSONEq(t, `{"type":"OBJECT","properties":{}}`, string(gemFallback))

	agFallback, agChanged, err := CleanAntigravitySchema(jsontext.Value("null"))
	require.NoError(t, err)
	require.True(t, agChanged)
	require.Contains(t, string(agFallback), `"reason"`)

	_, _, err = CleanGeminiSchema(jsontext.Value(`["not-an-object"]`))
	require.Error(t, err)
	_, _, err = CleanAntigravitySchema(jsontext.Value(`"scalar"`))
	require.Error(t, err)
}

// TestCleanSchemas_BooleanAndEmptyEnumsAvoidsUpstreamInvalidArgument feeds
// boolean enum parameters and empty enum inputs into both CleanGeminiSchema and
// CleanAntigravitySchema. Both cleaners must preserve boolean wire types,
// remove empty enum entries, and produce schemas that pass request validation.
func TestCleanSchemas_BooleanAndEmptyEnumsAvoidsUpstreamInvalidArgument(t *testing.T) {
	raw := jsontext.Value(`{
		"type": "object",
		"properties": {
			"allowAsync": {"type": "boolean", "enum": [true]},
			"emptyStr": {"type": "string", "enum": [""]},
			"emptyArr": {"type": "string", "enum": []},
			"partial": {"type": "string", "enum": ["", "ok"]},
			"nullEnum": {"type": "string", "enum": null},
			"scalarEnum": {"type": "string", "enum": "bad"}
		},
		"required": ["allowAsync"]
	}`)

	agCleaned, agChanged, err := CleanAntigravitySchema(raw)
	require.NoError(t, err)
	require.True(t, agChanged)
	agReq := []byte(`{"tools":[{"functionDeclarations":[{"name":"mcp__codex_tui_create_worktree","parameters":` + string(agCleaned) + `}]}],"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	require.Empty(t, testkit.ValidateGeminiRequest(agReq, testkit.RequestValidationOptions{
		DialectRules: []string{"antigravity-schema"},
	}))
	agStr := string(agCleaned)
	require.Contains(t, agStr, `"allowAsync":{"description":"[Constraint: enum: true]","type":"boolean"}`)
	require.Contains(t, agStr, `"emptyStr":{"type":"string"}`)
	require.Contains(t, agStr, `"emptyArr":{"type":"string"}`)
	require.Contains(t, agStr, `"partial":{"enum":["ok"],"type":"string"}`)
	require.Contains(t, agStr, `"nullEnum":{"type":"string"}`)
	require.Contains(t, agStr, `"scalarEnum":{"type":"string"}`)

	gemCleaned, gemChanged, err := CleanGeminiSchema(raw)
	require.NoError(t, err)
	require.True(t, gemChanged)
	gemReq := []byte(`{"tools":[{"functionDeclarations":[{"name":"mcp__codex_tui_create_worktree","parameters":` + string(gemCleaned) + `}]}],"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	require.Empty(t, testkit.ValidateGeminiRequest(gemReq, testkit.RequestValidationOptions{}))
	gemStr := string(gemCleaned)
	require.Contains(t, gemStr, `"allowAsync":{"type":"BOOLEAN"}`)
	require.Contains(t, gemStr, `"emptyStr":{"type":"STRING"}`)
	require.Contains(t, gemStr, `"emptyArr":{"type":"STRING"}`)
	require.Contains(t, gemStr, `"partial":{"enum":["ok"],"type":"STRING"}`)
	require.Contains(t, gemStr, `"nullEnum":{"type":"STRING"}`)
	require.Contains(t, gemStr, `"scalarEnum":{"type":"STRING"}`)
}

// TestCleanGeminiSchemaKeepsOnlyDocumentedFields covers the keywords that MCP tools
// send and Vertex AI rejects: none may remain, and the model must still read the
// constraints in the description.
func TestCleanGeminiSchemaKeepsOnlyDocumentedFields(t *testing.T) {
	raw := jsontext.Value(`{
		"type":"object","description":"Args","propertyNames":{"pattern":"^a"},"not":{"required":["b"]},
		"properties":{
			"not":{"type":"string","format":"uri"},
			"when":{"type":"string","format":"date-time"},
			"kind":{"const":"file"},
			"both":{"enum":["a","b"],"const":"b","type":"string"},
			"num":{"type":"number","const":3,"examples":[1]},
			"pick":{"oneOf":[{"type":"string","multipleOf":2},{"type":"integer"}]},
			"pair":{"type":"array","prefixItems":[{"type":"number"},{"type":"number"}]},
			"tuple":{"type":"array","items":[{"type":"string"},{"type":"number"}]},
			"list":{"type":["array","null"]},
			"any":true,
			"anyList":{"type":"array","items":true},
			"anyBranch":{"anyOf":[true,{"type":"string"}]},
			"obj":{"type":"object","default":{"type":"x","$ref":"kept"}}
		}
	}`)
	first, changed, err := CleanGeminiSchema(raw)
	require.NoError(t, err)
	require.True(t, changed)
	second, _, err := CleanGeminiSchema(raw)
	require.NoError(t, err)
	require.Equal(t, string(first), string(second))
	require.JSONEq(t, `{
		"type":"OBJECT","description":"Args [Constraint: not: {\"required\":[\"b\"]}, propertyNames: {\"pattern\":\"^a\"}]",
		"properties":{
			"not":{"type":"STRING","description":"[Constraint: format: uri]"},
			"when":{"type":"STRING","format":"date-time"},
			"kind":{"type":"STRING","enum":["file"]},
			"both":{"type":"STRING","enum":["b"]},
			"num":{"type":"NUMBER"},
			"pick":{"anyOf":[{"type":"STRING","description":"[Constraint: multipleOf: 2]"},{"type":"INTEGER"}]},
			"pair":{"type":"ARRAY","items":{"type":"NUMBER"},"description":"[Constraint: prefixItems: [{\"type\":\"number\"},{\"type\":\"number\"}]]"},
			"tuple":{"type":"ARRAY","items":{"type":"STRING"},"description":"[Constraint: items: [{\"type\":\"string\"},{\"type\":\"number\"}]]"},
			"list":{"type":"ARRAY","items":{"type":"STRING"}},
			"any":{},
			"anyList":{"type":"ARRAY","items":{"type":"STRING"}},
			"anyBranch":{"anyOf":[{},{"type":"STRING"}]},
			"obj":{"type":"OBJECT","default":{"type":"x","$ref":"kept"}}
		}
	}`, string(first))
}
