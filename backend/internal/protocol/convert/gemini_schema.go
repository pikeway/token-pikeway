package convert

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// gemini_schema.go rewrites Gemini schemas into standard JSON Schema when the
// request leaves the Gemini protocol. Google's Schema message spells types as
// enum names such as OBJECT and int64 limits such as maxItems as strings, while
// OpenAI and Anthropic accept only lowercase JSON Schema names and numbers. Same-protocol routes keep the client's spelling,
// so the rewrite belongs to conversion and not to the Gemini decoder.

// geminiSchemaTypes maps the Type enum of Google's Schema message to JSON Schema.
var geminiSchemaTypes = map[string]string{
	"STRING":  "string",
	"NUMBER":  "number",
	"INTEGER": "integer",
	"BOOLEAN": "boolean",
	"ARRAY":   "array",
	"OBJECT":  "object",
	"NULL":    "null",
}

// standardizeGeminiSchemas rewrites function tool schemas and the output schema
// in place and records LossSchemaApproximated for every rewritten schema.
func standardizeGeminiSchemas(req *ir.Request, coords *sourceCoords, route Route) []ir.Loss {
	if route.Client != protocol.ProtocolGeminiGenerateContent || route.Upstream == protocol.ProtocolGeminiGenerateContent {
		return nil
	}
	var losses []ir.Loss
	for i := range req.Tools {
		if req.Tools[i].Kind != ir.ToolFunction {
			continue
		}
		schema, changed := standardizeGeminiSchema(req.Tools[i].InputSchema)
		if !changed {
			continue
		}
		req.Tools[i].InputSchema = schema
		if origIdx := coords.origToolIndex(i); origIdx >= 0 {
			losses = append(losses, ir.Loss{
				Kind:   ir.LossSchemaApproximated,
				Path:   fmt.Sprintf("tools[%d]", origIdx),
				Detail: "json_schema",
			})
		}
	}
	if req.Output != nil {
		if schema, changed := standardizeGeminiSchema(req.Output.Schema); changed {
			req.Output.Schema = schema
			losses = append(losses, ir.Loss{
				Kind:   ir.LossSchemaApproximated,
				Path:   "output.schema",
				Detail: "json_schema",
			})
		}
	}
	return losses
}

// standardizeGeminiSchema returns raw with JSON Schema type names and numeric
// size limits in every subschema, and false when nothing needed rewriting. It descends only into
// keywords that hold schemas, so property names, enums and defaults stay as they are.
func standardizeGeminiSchema(raw json.RawMessage) (json.RawMessage, bool) {
	var node schemaObject
	if json.Unmarshal(raw, &node) != nil || node == nil {
		return raw, false
	}
	changed := false
	for keyword, value := range node {
		var rewritten json.RawMessage
		var ok bool
		switch keyword {
		case "type":
			rewritten, ok = standardizeGeminiType(value)
		case "properties", "patternProperties", "$defs", "definitions":
			rewritten, ok = standardizeGeminiSchemaMap(value)
		case "anyOf", "oneOf", "allOf", "prefixItems":
			rewritten, ok = standardizeGeminiSchemaList(value)
		case "items", "additionalProperties", "not":
			rewritten, ok = standardizeGeminiSchema(value)
		case "minLength", "maxLength", "minItems", "maxItems", "minProperties", "maxProperties":
			rewritten, ok = standardizeGeminiLimit(value)
		}
		if !ok {
			continue
		}
		changed = true
		if rewritten == nil {
			delete(node, keyword)
			continue
		}
		node[keyword] = rewritten
	}
	if !changed {
		return raw, false
	}
	return encodeSchemaPart(raw, node)
}

// standardizeGeminiType maps one type name or a list of them. TYPE_UNSPECIFIED
// states no constraint, so it returns nil to remove the keyword.
func standardizeGeminiType(raw json.RawMessage) (json.RawMessage, bool) {
	var name string
	if json.Unmarshal(raw, &name) == nil {
		if name == "TYPE_UNSPECIFIED" {
			return nil, true
		}
		standard, ok := geminiSchemaTypes[strings.ToUpper(name)]
		if !ok || standard == name {
			return raw, false
		}
		return encodeSchemaPart(raw, standard)
	}
	var names []string
	if json.Unmarshal(raw, &names) != nil {
		return raw, false
	}
	changed := false
	for i, name := range names {
		if standard, ok := geminiSchemaTypes[strings.ToUpper(name)]; ok && standard != name {
			names[i] = standard
			changed = true
		}
	}
	if !changed {
		return raw, false
	}
	return encodeSchemaPart(raw, names)
}

// standardizeGeminiLimit turns an int64 written as a string, the JSON form of
// protobuf, into a number.
func standardizeGeminiLimit(raw json.RawMessage) (json.RawMessage, bool) {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return raw, false
	}
	limit, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return raw, false
	}
	return encodeSchemaPart(raw, limit)
}

func standardizeGeminiSchemaMap(raw json.RawMessage) (json.RawMessage, bool) {
	var schemas schemaObject
	if json.Unmarshal(raw, &schemas) != nil {
		return raw, false
	}
	changed := false
	for name, schema := range schemas {
		if rewritten, ok := standardizeGeminiSchema(schema); ok {
			schemas[name] = rewritten
			changed = true
		}
	}
	if !changed {
		return raw, false
	}
	return encodeSchemaPart(raw, schemas)
}

func standardizeGeminiSchemaList(raw json.RawMessage) (json.RawMessage, bool) {
	var schemas []json.RawMessage
	if json.Unmarshal(raw, &schemas) != nil {
		return raw, false
	}
	changed := false
	for i, schema := range schemas {
		if rewritten, ok := standardizeGeminiSchema(schema); ok {
			schemas[i] = rewritten
			changed = true
		}
	}
	if !changed {
		return raw, false
	}
	return encodeSchemaPart(raw, schemas)
}

// encodeSchemaPart encodes a rewritten part, or keeps raw if encoding fails.
func encodeSchemaPart(raw json.RawMessage, value any) (json.RawMessage, bool) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return raw, false
	}
	return encoded, true
}
