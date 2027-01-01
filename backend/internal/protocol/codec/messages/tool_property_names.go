package messages

import (
	"encoding/json/jsontext"
	"regexp"
)

// tool_property_names.go keeps function tools usable when their schema names a
// property that Claude refuses. OpenAI and MCP tools use names such as
// "not[labels]", and one of them fails every request that declares the tool.
// Claude reads tool schemas as prompt text, so the original schema moves into the
// description and input_schema becomes an open object. Names stay exact, and
// neither history nor tool calls in responses need rewriting.

const (
	// maxPropertySchemaDepth bounds the inspected nesting. Deeper schemas count as
	// refused, because the open object is always accepted.
	maxPropertySchemaDepth = 256
	// embeddedSchemaIntro introduces the original schema in the description.
	embeddedSchemaIntro = "The input object must conform to the following JSON Schema. Use its property names exactly as written, including any characters such as brackets:\n"
	// openObjectSchema accepts any object without suggesting that it has no properties.
	openObjectSchema = `{"type":"object"}`
)

// acceptedPropertyName matches the property names Claude accepts in input_schema.
var acceptedPropertyName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

// embedRefusedToolSchema replaces the schema of tool with an open object and
// appends the original to its description when Claude would refuse a property
// name. It also removes strict, which cannot enforce the open object, and
// reports whether it changed the tool.
func embedRefusedToolSchema(tool *wireToolWrite) bool {
	if !hasRefusedPropertyName(tool.InputSchema, 0) {
		return false
	}
	if tool.Description != "" {
		tool.Description += "\n\n"
	}
	tool.Description += embeddedSchemaIntro + string(tool.InputSchema)
	tool.InputSchema = jsontext.Value(openObjectSchema)
	tool.Strict = nil
	return true
}

// hasRefusedPropertyName searches schema positions only, so names inside const,
// default, enum or examples values do not count.
func hasRefusedPropertyName(schema jsontext.Value, depth int) bool {
	var keywords map[string]jsontext.Value
	if unmarshalJSONObject(schema, &keywords) != nil {
		return false
	}
	if depth > maxPropertySchemaDepth {
		return true
	}
	for keyword, value := range keywords {
		var children []jsontext.Value
		switch keyword {
		case "properties", "$defs", "definitions", "patternProperties", "dependentSchemas":
			var named map[string]jsontext.Value
			_ = unmarshalJSONObject(value, &named)
			for name, child := range named {
				if keyword == "properties" && !acceptedPropertyName.MatchString(name) {
					return true
				}
				children = append(children, child)
			}
		case "allOf", "anyOf", "oneOf", "prefixItems":
			_ = unmarshalJSONValue(value, &children)
		case "items":
			if unmarshalJSONValue(value, &children) != nil {
				children = []jsontext.Value{value}
			}
		case "additionalProperties", "unevaluatedProperties", "unevaluatedItems", "additionalItems",
			"contains", "propertyNames", "not", "if", "then", "else":
			children = []jsontext.Value{value}
		}
		for _, child := range children {
			if hasRefusedPropertyName(child, depth+1) {
				return true
			}
		}
	}
	return false
}
