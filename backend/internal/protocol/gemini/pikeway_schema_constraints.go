package gemini

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// pikeway_schema_constraints.go preserves string const intersections before restricted schema cleaning.

// ValidatePikewayStringConstraints rejects unrepresentable or contradictory string
// literals before a cleaner can erase their evidence. Data values under default,
// enum, const, and example are not traversed as schemas.
func ValidatePikewayStringConstraints(schema map[string]any) error {
	return validatePikewayStringConstraints(schema, "$")
}

func validatePikewayStringConstraints(schema map[string]any, path string) error {
	if constant, ok := schema["const"].(string); ok {
		if constant == "" {
			return fmt.Errorf("%s: empty string const cannot be represented by Gemini enum", path)
		}
		if raw, exists := schema["enum"]; exists {
			values, ok := raw.([]any)
			if !ok || !slices.Contains(values, any(constant)) {
				return fmt.Errorf("%s: string const and enum have an unsatisfiable intersection", path)
			}
		}
		if raw, exists := schema["type"]; exists {
			allowsString := false
			switch kind := raw.(type) {
			case string:
				allowsString = strings.EqualFold(kind, "string")
			case []any:
				for _, value := range kind {
					if name, ok := value.(string); ok && strings.EqualFold(name, "string") {
						allowsString = true
					}
				}
			}
			if !allowsString {
				return fmt.Errorf("%s: string const contradicts schema type", path)
			}
		}
	}
	for _, key := range []string{"properties", "$defs", "definitions", "patternProperties", "dependentSchemas"} {
		if children, ok := schema[key].(map[string]any); ok {
			for _, name := range slices.Sorted(maps.Keys(children)) {
				if child, ok := children[name].(map[string]any); ok {
					if err := validatePikewayStringConstraints(child, path+"."+key+"."+name); err != nil {
						return err
					}
				}
			}
		}
	}
	for _, key := range []string{"items", "additionalProperties", "contains", "not", "if", "then", "else"} {
		if child, ok := schema[key].(map[string]any); ok {
			if err := validatePikewayStringConstraints(child, path+"."+key); err != nil {
				return err
			}
		}
	}
	for _, key := range []string{"items", "prefixItems", "allOf", "anyOf", "oneOf"} {
		if children, ok := schema[key].([]any); ok {
			for i, value := range children {
				if child, ok := value.(map[string]any); ok {
					if err := validatePikewayStringConstraints(child, fmt.Sprintf("%s.%s[%d]", path, key, i)); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// FoldPikewayStringConst narrows an existing enum to its string constant. The
// checked entry points reject empty intersections before normalization drops enums.
func FoldPikewayStringConst(target, source map[string]any) bool {
	constant, ok := source["const"].(string)
	if !ok {
		return false
	}
	values := []any{constant}
	if existing, hasEnum := source["enum"].([]any); hasEnum && !slices.Contains(existing, any(constant)) {
		values = []any{}
		appendConstraintHint(target, "unsatisfiable string const/enum intersection")
	}
	if constant == "" {
		appendConstraintHint(target, "const is the empty string; enum cannot represent it")
	}
	target["enum"] = values
	if _, exists := target["type"]; !exists {
		target["type"] = "string"
	}
	delete(target, "const")
	return true
}

// CleanPikewayJSONSchema returns an explicit error for constraints the restricted
// cleaner cannot preserve, including schemas used by native Antigravity requests.
func CleanPikewayJSONSchema(schema map[string]any) (map[string]any, error) {
	if err := ValidatePikewayStringConstraints(schema); err != nil {
		return nil, err
	}
	return CleanJSONSchema(schema), nil
}
