package generatecontent

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol/gemini"
	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// schema.go implements pure JSON Schema cleaning routines for standard Google
// Gemini (SchemaGemini) and Antigravity internal Gemini (SchemaAntigravity)
// function declarations and structured output schemas. Gemini FunctionDeclaration
// parameters reject Draft-07/2020-12 keywords such as $schema, $ref, $defs, and
// additionalProperties, while Antigravity enforces a strict seven-key whitelist.
//
// CleanGeminiSchema rewrites standard Gemini schemas while preserving json/v2
// lossless numbers: keeping only documented Schema fields and user-defined
// property names inside properties maps, moving other constraints into
// description text, converting type strings to
// uppercase, selecting the first non-null branch of type arrays, normalizing
// non-empty scalar enum entries to JSON strings while dropping unsupported
// boolean or empty enums, and folding integer exclusiveMinimum bounds into
// inclusive minimum. CleanAntigravitySchema delegates map normalization and
// [undefined] pruning to protocol/gemini so native Gemini and cross-protocol
// Antigravity paths share one canonical seven-key schema cleaner.

var (
	// geminiSchemaKeys lists the fields of the documented Gemini and Vertex AI Schema
	// type that CleanGeminiSchema keeps at schema object levels. Any other keyword in
	// a function declaration makes the upstream reject the whole request with 400.
	geminiSchemaKeys = map[string]bool{
		"type": true, "format": true, "title": true, "description": true, "nullable": true, "default": true,
		"items": true, "enum": true, "properties": true, "propertyOrdering": true, "required": true,
		"minProperties": true, "maxProperties": true, "minimum": true, "maximum": true,
		"pattern": true, "example": true, "anyOf": true,
	}

	// geminiSilentSchemaKeys lists keywords that disappear without a description hint:
	// reference plumbing, annotations, and length bounds that tool authors often emit.
	geminiSilentSchemaKeys = map[string]bool{
		"definitions":          true,
		"additionalProperties": true,
		"patternProperties":    true,
		"minLength":            true,
		"maxLength":            true,
		"minItems":             true,
		"maxItems":             true,
		"exclusiveMinimum":     true,
		"deprecated":           true,
		"examples":             true,
	}

	// geminiSchemaFormats lists the documented format values per schema type.
	geminiSchemaFormats = map[string][]string{
		"STRING":  {"email", "byte", "date", "date-time", "password", "enum"},
		"NUMBER":  {"float", "double"},
		"INTEGER": {"int32", "int64"},
	}
)

// schemaNumber preserves exact raw JSON numeric tokens across schema decoding,
// integer exclusiveMinimum increments, and deterministic re-serialization.
type schemaNumber string

// MarshalJSONTo writes n directly into enc as a raw JSON numeric token without
// float64 rounding or exponent rewriting. Invalid numeric literals return the
// underlying encoder error from enc.WriteValue.
func (n schemaNumber) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteValue(jsontext.Value(n))
}

// String returns the exact decimal JSON spelling of n for fmt display formatting.
func (n schemaNumber) String() string {
	return string(n)
}

// CleanGeminiSchema cleans raw for standard Gemini FunctionDeclaration.parameters
// or generationConfig.responseSchema and reports whether the canonical JSON
// changed from raw. Empty or null inputs synthesize {"properties":{},"type":"OBJECT"}
// and report approximated=true, while non-object schemas return an error.
func CleanGeminiSchema(raw jsontext.Value) (jsontext.Value, bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return jsontext.Value(`{"properties":{},"type":"OBJECT"}`), true, nil
	}

	parsed, err := decodeSchemaMap(trimmed)
	if err != nil {
		return nil, false, err
	}
	origBytes, err := marshalDeterministic(parsed)
	if err != nil {
		return nil, false, err
	}

	if err := gemini.ValidatePikewayStringConstraints(parsed); err != nil {
		return nil, false, err
	} // Pikeway: reject conflicting literals.
	cleaned := CleanGeminiSchemaMap(parsed)
	outBytes, err := marshalDeterministic(cleaned)
	if err != nil {
		return nil, false, err
	}
	return jsontext.Value(outBytes), !bytes.Equal(origBytes, outBytes), nil
}

// CleanGeminiSchemaMap rebuilds a decoded JSON Schema map for standard Gemini
// endpoints without mutating caller-owned containers. Nil input maps return nil
// without allocating a fallback object.
func CleanGeminiSchemaMap(schema map[string]any) map[string]any {
	if schema == nil {
		return nil
	}
	cleaned, _ := cleanGeminiSchemaValue(schema).(map[string]any)
	return cleaned
}

// cleanGeminiSchemaValue recursively cleans one schema value while preserving
// arbitrary user-defined property names inside "properties" maps. Nil inputs
// return nil and scalar tokens return unchanged.
//
// Standard Gemini parameters forbid Draft-2020-12 keywords, require single
// uppercase type names, require non-empty string enum literals, and reject
// exclusiveMinimum. Treating entries inside "properties" as user-named
// sub-schemas avoids deleting legitimate tool parameters named "deprecated" or
// "minLength", while INTEGER exclusiveMinimum bounds increment into inclusive
// minimum values when stronger.
func cleanGeminiSchemaValue(schema any) any {
	if schema == nil {
		return nil
	}
	switch v := schema.(type) {
	case map[string]any:
		cleaned := make(map[string]any, len(v))
		dropped := make(map[string]any)
		for key, value := range v {
			if key == "oneOf" && v["anyOf"] == nil {
				key = "anyOf"
			}
			if key == "const" || geminiSilentSchemaKeys[key] || strings.HasPrefix(key, "$") {
				continue
			}
			if !geminiSchemaKeys[key] {
				dropped[key] = value
				continue
			}
			switch key {
			case "properties":
				if propMap, ok := value.(map[string]any); ok {
					cleanedProps := make(map[string]any, len(propMap))
					for propName, propVal := range propMap {
						cleanedProps[propName] = cleanGeminiSchemaValue(propVal)
					}
					cleaned[key] = cleanedProps
				}
			case "items":
				if items, ok := value.(map[string]any); ok {
					cleaned[key] = cleanGeminiSchemaValue(items)
				} else if tuple, ok := value.([]any); ok {
					dropped[key] = tuple
				}
			case "anyOf":
				if branches, ok := value.([]any); ok {
					cleaned[key] = cleanGeminiSchemaValue(branches)
				}
			default:
				// Values such as default and example are data, not schemas.
				cleaned[key] = value
			}
		}
		foldGeminiConst(cleaned, v)

		// Standard Gemini Schema.type expects a single uppercase type name; type
		// arrays pick their first non-null string or drop "type" when none exists.
		if typeStr, ok := cleaned["type"].(string); ok {
			cleaned["type"] = strings.ToUpper(typeStr)
		} else if typeArr, ok := cleaned["type"].([]any); ok {
			selected := ""
			for _, elem := range typeArr {
				if name, isStr := elem.(string); isStr && !strings.EqualFold(name, "null") {
					selected = strings.ToUpper(name)
					break
				}
			}
			if selected != "" {
				cleaned["type"] = selected
			} else {
				delete(cleaned, "type")
			}
		}

		// Standard Gemini Schema.enum only accepts non-empty strings on STRING
		// schemas; remove enum on BOOLEAN fields to keep the boolean wire type
		// and drop non-slice, empty, empty-string-only, or compound enum values.
		if rawEnum, hasEnum := cleaned["enum"]; hasEnum {
			enumSlice, ok := rawEnum.([]any)
			if !ok || cleaned["type"] == "BOOLEAN" {
				delete(cleaned, "enum")
			} else if normalized, valid := normalizeGeminiEnum(enumSlice); valid {
				cleaned["enum"] = normalized
			} else {
				delete(cleaned, "enum")
			}
		}

		// Convert integer exclusiveMinimum into an incremented inclusive minimum
		// when no stronger minimum bound is already present on the schema.
		if cleaned["type"] == "INTEGER" {
			if minVal, ok := incrementIntegralSchemaBound(v["exclusiveMinimum"]); ok {
				if existing, exists := cleaned["minimum"]; !exists || schemaNumberLess(existing, minVal) {
					cleaned["minimum"] = minVal
				}
			}
		}

		if format, ok := cleaned["format"].(string); ok {
			name, _ := cleaned["type"].(string)
			if !slices.Contains(geminiSchemaFormats[name], format) {
				dropped["format"] = format
				delete(cleaned, "format")
			}
		}

		// Gemini requires items on every ARRAY. Tuples declare it per position.
		if cleaned["type"] == "ARRAY" {
			if items, ok := cleaned["items"].(map[string]any); !ok || len(items) == 0 {
				cleaned["items"] = tupleItemSchema(v)
			}
		}
		describeDroppedConstraints(cleaned, dropped)
		return cleaned

	case []any:
		cleaned := make([]any, len(v))
		for i, item := range v {
			cleaned[i] = cleanGeminiSchemaValue(item)
		}
		return cleaned

	case bool:
		// JSON Schema allows true and false as schemas; Gemini accepts only objects.
		return map[string]any{}

	default:
		return v
	}
}

// foldGeminiConst turns a string const into a one-value enum, because the Gemini
// Schema has no const. It keeps only values an existing enum allows. Constants of
// other types cannot be written as an enum and are dropped.
func foldGeminiConst(cleaned, source map[string]any) {
	if gemini.FoldPikewayStringConst(cleaned, source) {
		return
	} // Pikeway: intersect string constraints.
	value, ok := source["const"].(string)
	if !ok {
		return
	}
	if existing, hasEnum := source["enum"].([]any); !hasEnum || slices.Contains(existing, any(value)) {
		cleaned["enum"] = []any{value}
	}
	if _, hasType := cleaned["type"]; !hasType {
		cleaned["type"] = "STRING"
	}
}

// tupleItemSchema selects items for an array that has none of its own: the shared
// type of its tuple positions, or a string when they differ or are absent.
func tupleItemSchema(source map[string]any) map[string]any {
	positions, ok := source["prefixItems"].([]any)
	if !ok {
		positions, _ = source["items"].([]any)
	}
	name := ""
	for _, position := range positions {
		schema, _ := cleanGeminiSchemaValue(position).(map[string]any)
		current, _ := schema["type"].(string)
		switch current {
		case "STRING", "NUMBER", "INTEGER", "BOOLEAN":
		default:
			return map[string]any{"type": "STRING"}
		}
		if name != "" && name != current {
			return map[string]any{"type": "STRING"}
		}
		name = current
	}
	if name == "" {
		name = "STRING"
	}
	return map[string]any{"type": name}
}

// describeDroppedConstraints appends removed keywords to the description, so the
// model still reads them. Sorted keys give the same request bytes on every turn,
// which upstream prefix caching depends on.
func describeDroppedConstraints(cleaned, dropped map[string]any) {
	hints := make([]string, 0, len(dropped))
	for _, key := range slices.Sorted(maps.Keys(dropped)) {
		text, ok := dropped[key].(string)
		if !ok {
			encoded, err := marshalDeterministic(dropped[key])
			if err != nil {
				continue
			}
			text = string(encoded)
		}
		hints = append(hints, key+": "+text)
	}
	if len(hints) == 0 {
		return
	}
	hint := "[Constraint: " + strings.Join(hints, ", ") + "]"
	if description, _ := cleaned["description"].(string); strings.TrimSpace(description) != "" {
		hint = description + " " + hint
	}
	cleaned["description"] = hint
}

// normalizeGeminiEnum converts scalar enum values into non-empty JSON-formatted
// strings for Gemini's string-only enum constraint. Empty strings are omitted;
// when any element is a map, array, or unsupported Go type, or when no
// non-empty values remain, it returns (nil, false) so callers omit the invalid
// enum.
func normalizeGeminiEnum(values []any) ([]any, bool) {
	normalized := make([]any, 0, len(values))
	for _, val := range values {
		if s, ok := val.(string); ok {
			if s != "" {
				normalized = append(normalized, s)
			}
			continue
		}
		switch val.(type) {
		case nil, bool, float32, float64, int, int8, int16, int32, int64,
			uint, uint8, uint16, uint32, uint64, schemaNumber:
			encoded, err := marshalDeterministic(val)
			if err != nil {
				return nil, false
			}
			if len(encoded) > 0 {
				normalized = append(normalized, string(encoded))
			}
		default:
			return nil, false
		}
	}
	if len(normalized) == 0 {
		return nil, false
	}
	return normalized, true
}

// incrementIntegralSchemaBound adds one to an integral exclusiveMinimum value to
// form an equivalent inclusive INTEGER minimum bound. Fractional numbers, NaN or
// Inf floats, integer overflows, and float64 precision loss return (nil, false).
func incrementIntegralSchemaBound(value any) (any, bool) {
	switch v := value.(type) {
	case schemaNumber:
		if i, err := strconv.ParseInt(string(v), 10, 64); err == nil {
			if i == math.MaxInt64 {
				return nil, false
			}
			return schemaNumber(strconv.FormatInt(i+1, 10)), true
		}
		f, err := strconv.ParseFloat(string(v), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) || f+1 <= f {
			return nil, false
		}
		return f + 1, true
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) || v+1 <= v {
			return nil, false
		}
		return v + 1, true
	case int:
		if v == math.MaxInt {
			return nil, false
		}
		return v + 1, true
	case int64:
		if v == math.MaxInt64 {
			return nil, false
		}
		return v + 1, true
	default:
		return nil, false
	}
}

// schemaNumberLess compares two finite schema numbers via float64 conversion.
func schemaNumberLess(left, right any) bool {
	lVal, lOK := schemaNumberFloat64(left)
	rVal, rOK := schemaNumberFloat64(right)
	return lOK && rOK && lVal < rVal
}

// schemaNumberFloat64 converts a supported numeric schema value into a finite
// float64 for inclusive bound comparison. Non-numeric Go types, unparseable
// numeric strings, NaN values, and infinities return (0, false).
func schemaNumberFloat64(value any) (float64, bool) {
	switch v := value.(type) {
	case schemaNumber:
		f, err := strconv.ParseFloat(string(v), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	case float64:
		return v, !math.IsNaN(v) && !math.IsInf(v, 0)
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	default:
		return 0, false
	}
}

// CleanAntigravitySchema cleans raw for Antigravity's strict seven-key Gemini
// schema dialect, pruning "[undefined]" sentinels, expanding root $defs/$ref
// definitions, migrating unsupported constraints into description hints, and
// injecting the required "reason" placeholder on empty lowercase object schemas.
// It returns the deterministic JSON bytes and whether canonical JSON changed.
func CleanAntigravitySchema(raw jsontext.Value) (jsontext.Value, bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		empty := map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		}
		cleaned := gemini.CleanJSONSchema(empty)
		outBytes, err := marshalDeterministic(cleaned)
		if err != nil {
			return nil, false, err
		}
		return jsontext.Value(outBytes), true, nil
	}

	parsed, err := decodeSchemaMap(trimmed)
	if err != nil {
		return nil, false, err
	}
	origBytes, err := marshalDeterministic(parsed)
	if err != nil {
		return nil, false, err
	}

	gemini.DeepCleanUndefined(parsed)
	cleaned, err := gemini.CleanPikewayJSONSchema(parsed)
	if err != nil {
		return nil, false, err
	} // Pikeway: reject conflicting literals.
	outBytes, err := marshalDeterministic(cleaned)
	if err != nil {
		return nil, false, err
	}
	return jsontext.Value(outBytes), !bytes.Equal(origBytes, outBytes), nil
}

// decodeSchemaMap parses trimmed JSON object bytes into a map[string]any while
// keeping JSON numbers as exact schemaNumber tokens. Empty inputs, non-object
// roots, duplicate object keys, or trailing JSON tokens return an error.
func decodeSchemaMap(trimmed []byte) (map[string]any, error) {
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("schema must be a JSON object")
	}
	dec := wirejson.NewDecoder(trimmed)
	val, err := readLosslessSchemaValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.ReadToken(); err == nil {
		return nil, errors.New("trailing JSON token after schema object")
	}
	m, ok := val.(map[string]any)
	if !ok {
		return nil, errors.New("schema root must be a JSON object")
	}
	return m, nil
}

// readLosslessSchemaValue consumes one complete JSON value from dec into
// map[string]any, []any, string, bool, nil, or schemaNumber. Syntax errors or
// duplicate object member names detected by dec return an error immediately.
func readLosslessSchemaValue(dec *jsontext.Decoder) (any, error) {
	tok, err := dec.ReadToken()
	if err != nil {
		return nil, err
	}
	switch tok.Kind() {
	case 'n':
		return nil, nil
	case 't':
		return true, nil
	case 'f':
		return false, nil
	case '"':
		return tok.String(), nil
	case '0':
		return schemaNumber(tok.String()), nil
	case '{':
		obj := make(map[string]any)
		for dec.PeekKind() != '}' {
			kTok, err := dec.ReadToken()
			if err != nil {
				return nil, err
			}
			key := kTok.String()
			val, err := readLosslessSchemaValue(dec)
			if err != nil {
				return nil, err
			}
			obj[key] = val
		}
		if _, err := dec.ReadToken(); err != nil {
			return nil, err
		}
		return obj, nil
	case '[':
		arr := make([]any, 0)
		for dec.PeekKind() != ']' {
			elem, err := readLosslessSchemaValue(dec)
			if err != nil {
				return nil, err
			}
			arr = append(arr, elem)
		}
		if _, err := dec.ReadToken(); err != nil {
			return nil, err
		}
		return arr, nil
	default:
		return nil, fmt.Errorf("unexpected JSON token %v", tok.Kind())
	}
}
