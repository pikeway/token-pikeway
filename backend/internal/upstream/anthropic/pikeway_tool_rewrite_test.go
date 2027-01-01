package anthropic

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// pikeway_tool_rewrite_test.go checks immutable span edits and compares large-history allocation cost.

func TestPikewayToolRewritePreservesNestedReferences(t *testing.T) {
	body := []byte(`{ "n":9007199254740993,"tools":[{"name":"a\"b","input_schema":{}},{"type":"web_search_20250305","name":"a\"b"},{"name":"deferred","defer_loading":true,"cache_control":{"type":"ephemeral"}}],"tool_choice":{"type":"tool","name":"a\"b"},"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"id-a","name":"a\"b","input":{"name":"a\"b"}},{"type":"thinking","thinking":"a\"b","signature":"untouched"}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"id-a","content":[{"type":"tool_reference","tool_name":"a\"b"},{"type":"text","text":"a\"b"}]},{"type":"tool_search_tool_result","content":{"tool_references":[{"type":"tool_reference","tool_name":"a\"b"}]}}]}]}`)
	original := bytes.Clone(body)
	rw := &ToolNameRewrite{Forward: map[string]string{"a\"b": "longer_alias_天气", "deferred": "short"}}
	got := pikewayRewriteToolNames(body, rw)
	require.Equal(t, original, body)
	for _, path := range []string{"tools.0.name", "tool_choice.name", "messages.0.content.0.name", "messages.1.content.0.content.0.tool_name", "messages.1.content.1.content.tool_references.0.tool_name"} {
		require.Equal(t, "longer_alias_天气", gjson.GetBytes(got, path).String(), path)
	}
	for _, path := range []string{"tools.1.name", "messages.0.content.0.input.name", "messages.0.content.1.thinking", "messages.1.content.0.content.1.text"} {
		require.Equal(t, "a\"b", gjson.GetBytes(got, path).String(), path)
	}
	require.Equal(t, "9007199254740993", gjson.GetBytes(got, "n").Raw)
	require.False(t, gjson.GetBytes(got, "tools.2.cache_control").Exists())
	require.Equal(t, "short", gjson.GetBytes(got, "tools.2.name").String())
	require.Equal(t, "ephemeral", gjson.GetBytes(got, "tools.1.cache_control.type").String())
	require.Contains(t, string(got), `{ "n":9007199254740993`)
}

// TestToolChangesUseMappedNames checks that blocks which add or remove a tool in
// mid-conversation name it as the tools list does. Anthropic rejects a reference
// to a name that the list does not declare.
func TestToolChangesUseMappedNames(t *testing.T) {
	body := []byte(`{"tools":[{"name":"lookup","input_schema":{}}],"messages":[{"role":"user","content":[` +
		`{"type":"tool_addition","tool":{"type":"tool_reference","name":"lookup"}},` +
		`{"type":"tool_removal","tool":{"type":"tool_reference","name":"lookup"}},` +
		`{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"lookup","input_schema":{}}}},` +
		`{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"type":"web_search_20250305","name":"lookup"}}},` +
		`{"type":"tool_removal","tool":{"type":"mcp_connector","name":"lookup"}}]}]}`)
	got := ApplyToolNameRewriteToBody(body, &ToolNameRewrite{Forward: map[string]string{"lookup": "alias_lookup"}})
	for path, want := range map[string]string{
		"tools.0.name":                              "alias_lookup",
		"messages.0.content.0.tool.name":            "alias_lookup",
		"messages.0.content.1.tool.name":            "alias_lookup",
		"messages.0.content.2.tool.definition.name": "alias_lookup",
		"messages.0.content.3.tool.definition.name": "lookup",
		"messages.0.content.4.tool.name":            "lookup",
	} {
		require.Equal(t, want, gjson.GetBytes(got, path).String(), path)
	}
}

func BenchmarkPikewayToolRewriteHistory(b *testing.B) {
	var input strings.Builder
	_, _ = input.WriteString(`{"tools":[{"name":"lookup","input_schema":{},"cache_control":{"type":"ephemeral","ttl":"5m"}}],"messages":[`)
	for i := range 200 {
		if i > 0 {
			_ = input.WriteByte(',')
		}
		fmt.Fprintf(&input, `{"role":"assistant","content":[{"type":"tool_use","id":"t%d","name":"lookup","input":{"text":"%s"}}]}`, i, strings.Repeat("payload ", 128))
	}
	_, _ = input.WriteString(`]}`)
	body := []byte(input.String())
	rw := &ToolNameRewrite{Forward: map[string]string{"lookup": "alias_lookup"}}
	b.ReportAllocs()
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		_ = ApplyToolNameRewriteToBody(body, rw)
	}
}
