package convert

import (
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"slices"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// tool_schema.go rewrites tool schemas for Anthropic, which refuses oneOf,
// anyOf, and allOf at the root of a tool's input_schema and requires a root of
// type object. Codex declares some built-in tools that way, so converted
// requests failed with HTTP 400. Nested unions are accepted and stay as they are.
//
// The rewritten schema accepts at least every input the original accepted:
// alternatives contribute all their properties but only the required names they
// share, and a name declared more than once keeps every declaration in a nested
// union.

// maxRootUnionDepth bounds unions nested directly inside root unions and the
// local references between them.
const maxRootUnionDepth = 8

type schemaObject = map[string]json.RawMessage

// flattenRootUnionToolSchemas replaces root unions of function tool schemas in
// place and records LossSchemaApproximated for every rewritten declaration.
func flattenRootUnionToolSchemas(req *ir.Request, coords *sourceCoords) []ir.Loss {
	var losses []ir.Loss
	for i := range req.Tools {
		if req.Tools[i].Kind != ir.ToolFunction {
			continue
		}
		flat, ok := flattenRootUnions(req.Tools[i].InputSchema)
		if !ok {
			continue
		}
		req.Tools[i].InputSchema = flat
		if origIdx := coords.origToolIndex(i); origIdx >= 0 {
			losses = append(losses, ir.Loss{
				Kind:   ir.LossSchemaApproximated,
				Path:   fmt.Sprintf("tools[%d]", origIdx),
				Detail: "root_union",
			})
		}
	}
	return losses
}

// flattenRootUnions returns an object schema without root unions, or false when
// raw has none or cannot be decoded.
func flattenRootUnions(raw jsontext.Value) (jsontext.Value, bool) {
	var root schemaObject
	if err := json.Unmarshal(raw, &root); err != nil || root == nil {
		return nil, false
	}
	if !slices.ContainsFunc([]string{"oneOf", "anyOf", "allOf"}, func(k string) bool { _, ok := root[k]; return ok }) {
		return nil, false
	}
	mergeSchemaUnions(root, root, 0)
	root["type"] = json.RawMessage(`"object"`)
	if _, ok := root["properties"]; !ok {
		root["properties"] = json.RawMessage(`{}`)
	}
	out, err := json.Marshal(root)
	if err != nil {
		return nil, false
	}
	return out, true
}

// mergeSchemaUnions folds the unions of node into its own properties and
// required names. root resolves local references.
func mergeSchemaUnions(root, node schemaObject, depth int) {
	properties := schemaProperties(node)
	required := schemaRequired(node)
	changed := false
	for _, keyword := range []string{"allOf", "oneOf", "anyOf"} {
		raw, ok := node[keyword]
		if !ok {
			continue
		}
		delete(node, keyword)
		changed = true
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			continue
		}
		variants := map[string][]json.RawMessage{}
		var names []string // required names of the whole union
		first := true
		for _, item := range items {
			branch, ok := resolveSchemaBranch(root, item, depth)
			if !ok {
				continue // a tool input is always an object, so this branch never applies
			}
			for name, property := range schemaProperties(branch) {
				if !slices.ContainsFunc(variants[name], func(v json.RawMessage) bool { return equalJSON(v, property) }) {
					variants[name] = append(variants[name], property)
				}
			}
			branchRequired := schemaRequired(branch)
			if keyword == "allOf" || first {
				names = append(names, branchRequired...)
			} else {
				names = slices.DeleteFunc(names, func(name string) bool { return !slices.Contains(branchRequired, name) })
			}
			first = false
		}
		joiner := "anyOf"
		if keyword == "allOf" {
			joiner = "allOf"
		}
		for name, declared := range variants {
			property := joinSchemas(joiner, declared)
			// The node's own declaration applies together with the union's.
			if own, ok := properties[name]; ok && !equalJSON(own, property) {
				property = joinSchemas("allOf", []json.RawMessage{own, property})
			}
			properties[name] = property
		}
		required = append(required, names...)
	}
	if !changed {
		return
	}
	if len(properties) > 0 {
		if encoded, err := json.Marshal(properties); err == nil {
			node["properties"] = encoded
		}
	}
	slices.Sort(required)
	if required = slices.Compact(required); len(required) > 0 {
		if encoded, err := json.Marshal(required); err == nil {
			node["required"] = encoded
		}
	}
}

// resolveSchemaBranch decodes one union member, follows a local reference, and
// folds its own unions. Members that cannot describe an object report false.
func resolveSchemaBranch(root schemaObject, raw json.RawMessage, depth int) (schemaObject, bool) {
	if depth >= maxRootUnionDepth {
		return schemaObject{}, true
	}
	var branch schemaObject
	if json.Unmarshal(raw, &branch) != nil || branch == nil {
		// "true" allows any object and adds nothing; "false" allows none.
		return schemaObject{}, string(raw) == "true"
	}
	var ref string
	if json.Unmarshal(branch["$ref"], &ref) == nil && ref != "" {
		for _, container := range []string{"$defs", "definitions"} {
			name, ok := strings.CutPrefix(ref, "#/"+container+"/")
			if !ok {
				continue
			}
			var defs schemaObject
			if json.Unmarshal(root[container], &defs) == nil && defs[name] != nil {
				return resolveSchemaBranch(root, defs[name], depth+1)
			}
		}
		return schemaObject{}, true
	}
	if rawType, ok := branch["type"]; ok {
		var one string
		var many []string
		if json.Unmarshal(rawType, &one) == nil {
			many = []string{one}
		} else if json.Unmarshal(rawType, &many) != nil {
			return nil, false
		}
		if !slices.Contains(many, "object") {
			return nil, false
		}
	}
	mergeSchemaUnions(root, branch, depth+1)
	return branch, true
}

func schemaProperties(node schemaObject) schemaObject {
	var properties schemaObject
	if json.Unmarshal(node["properties"], &properties) != nil || properties == nil {
		return schemaObject{}
	}
	return properties
}

func schemaRequired(node schemaObject) []string {
	var required []string
	if json.Unmarshal(node["required"], &required) != nil {
		return nil
	}
	return required
}

func joinSchemas(keyword string, schemas []json.RawMessage) json.RawMessage {
	if len(schemas) == 1 {
		return schemas[0]
	}
	joined, err := json.Marshal(map[string][]json.RawMessage{keyword: schemas})
	if err != nil {
		return schemas[0]
	}
	return joined
}

func equalJSON(a, b json.RawMessage) bool {
	left, right := jsontext.Value(slices.Clone(a)), jsontext.Value(slices.Clone(b))
	return left.Canonicalize() == nil && right.Canonicalize() == nil && string(left) == string(right)
}
