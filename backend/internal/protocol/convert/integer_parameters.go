package convert

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

// integer_parameters.go corrects parameters that Codex declares as number but
// parses as integers. OpenAI models answer 1000, while others follow the schema
// and may answer 1000.0, which Codex rejects.

// integerParameters lists, per Codex tool, the parameters that Codex reads as
// integers. Other parameters, such as screen coordinates, may be fractions.
var integerParameters = map[string][]string{
	"exec_command":   {"yield_time_ms", "max_output_tokens", "timeout_ms"},
	"write_stdin":    {"session_id", "yield_time_ms", "max_output_tokens"},
	"sleep":          {"duration_ms"},
	"wait_agent":     {"timeout_ms"},
	"wait":           {"yield_time_ms", "max_tokens"},
	"tool_search":    {"limit"},
	"test_sync_tool": {"sleep_before_ms", "sleep_after_ms", "participants", "timeout_ms"},
	"create_goal":    {"token_budget"},
	"get_channels":   {"limit"},
	"list_threads":   {"limit", "max_chars_per_post"},
	"search_posts":   {"limit", "max_chars_per_post"},
	"read_thread":    {"limit", "max_chars_per_post"},
	"read_post":      {"offset_chars", "limit_chars"},

	"memories__list":              {"max_results"},
	"memories__read":              {"line_offset", "max_lines"},
	"memories__search":            {"context_lines", "max_results"},
	"history__list_windows":       {"limit"},
	"history__list_items":         {"limit", "max_chars_per_item"},
	"history__read_item":          {"offset_chars", "limit_chars"},
	"history__search_contents":    {"limit"},
	"notes__list_files_by_prefix": {"max_results"},
	"notes__read_file":            {"start_line", "stop_line"},
	"notes__search_contents":      {"max_matches_per_file", "max_files"},
	"image_gen__imagegen":         {"num_last_images_to_include"},
	"web__run":                    {"recency", "lineno", "id", "pageno", "duration", "num_games"},
}

// declareIntegerParameters changes the listed parameters of Codex tools from
// number to integer.
func declareIntegerParameters(req *ir.Request, coords *sourceCoords) []ir.Loss {
	var losses []ir.Loss
	for i := range req.Tools {
		tool := &req.Tools[i]
		if tool.Kind != ir.ToolFunction {
			continue
		}
		schema, changed := withIntegers(json.RawMessage(tool.InputSchema), integerParameters[codexToolName(tool.Name)], "")
		if !changed {
			continue
		}
		tool.InputSchema = []byte(schema)
		if origin := coords.origToolIndex(i); origin >= 0 {
			losses = append(losses, ir.Loss{Kind: ir.LossSchemaApproximated, Path: fmt.Sprintf("tools[%d]", origin), Detail: "integer"})
		}
	}
	return losses
}

// codexToolName removes the namespaces under which Codex offers the same tool.
func codexToolName(name string) string {
	for _, prefix := range []string{"functions__", "collab__", "collaboration__", "multi_agent_v1__"} {
		if bare, ok := strings.CutPrefix(name, prefix); ok {
			return bare
		}
	}
	return name
}

// withIntegers returns schema with type number replaced by integer in every
// property called one of names. property is the name schema belongs to.
func withIntegers(schema json.RawMessage, names []string, property string) (json.RawMessage, bool) {
	var node schemaObject
	if len(names) == 0 || json.Unmarshal(schema, &node) != nil || node == nil {
		return schema, false
	}
	changed := false
	if slices.Contains(names, property) {
		var kinds []string
		if string(node["type"]) == `"number"` {
			node["type"], changed = json.RawMessage(`"integer"`), true
		} else if json.Unmarshal(node["type"], &kinds) == nil && slices.Contains(kinds, "number") {
			kinds = slices.DeleteFunc(kinds, func(kind string) bool { return kind == "integer" })
			kinds[slices.Index(kinds, "number")] = "integer"
			node["type"], changed = rawJSON(kinds), true
		}
	}
	properties := schemaProperties(node)
	for name, child := range properties {
		if updated, ok := withIntegers(child, names, name); ok {
			properties[name] = updated
			node["properties"], changed = rawJSON(properties), true
		}
	}
	if updated, ok := withIntegers(node["items"], names, property); ok {
		node["items"], changed = updated, true
	}
	var branches []json.RawMessage
	if json.Unmarshal(node["anyOf"], &branches) == nil {
		for i, branch := range branches {
			if updated, ok := withIntegers(branch, names, property); ok {
				branches[i] = updated
				node["anyOf"], changed = rawJSON(branches), true
			}
		}
	}
	if !changed {
		return schema, false
	}
	return rawJSON(node), true
}

// rawJSON encodes values assembled from decoded JSON, which always succeeds.
func rawJSON(value any) json.RawMessage {
	encoded, _ := json.Marshal(value)
	return encoded
}
