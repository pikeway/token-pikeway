package anthropic

import (
	"bytes"
	"encoding/json"
	"sort"

	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// pikeway_tool_rewrite.go applies structured tool-name edits with one body copy.
// Offsets are collected against immutable source bytes, including nested search
// references and mid-conversation tool changes. Unrelated JSON spelling, large
// numeric values and signed blocks retain their bytes. Cache-breakpoint policy
// remains a separate final step.

type pikewayToolNameEdit struct {
	start int
	end   int
	value []byte
}

func pikewayRewriteToolNames(body []byte, rw *ToolNameRewrite) []byte {
	if rw == nil || len(rw.Forward) == 0 {
		return ApplyToolsLastCacheBreakpoint(body)
	}
	var edits []pikewayToolNameEdit
	add := func(name gjson.Result) {
		if name.Type != gjson.String {
			return
		}
		mapped, ok := rw.Forward[name.String()]
		if !ok || mapped == name.String() || name.Index < 0 || name.Index > len(body)-len(name.Raw) || !bytes.Equal(body[name.Index:name.Index+len(name.Raw)], []byte(name.Raw)) {
			return
		}
		encoded, err := json.Marshal(mapped)
		if err == nil {
			edits = append(edits, pikewayToolNameEdit{start: name.Index, end: name.Index + len(name.Raw), value: encoded})
		}
	}
	if tools := wirejson.ParseView(body).Get("tools"); tools.IsArray() {
		tools.ForEach(func(_, tool gjson.Result) bool {
			if ShouldMimicToolName(tool.Get("type").String()) {
				add(tool.Get("name"))
			}
			return true
		})
	}
	if choice := gjson.GetBytes(body, "tool_choice"); choice.Get("type").String() == "tool" {
		add(choice.Get("name"))
	}
	messages := wirejson.ParseView(body).Get("messages")
	if !messages.IsArray() {
		messages = gjson.Result{}
	}
	messages.ForEach(func(_, message gjson.Result) bool {
		content := message.Get("content")
		if !content.IsArray() {
			return true
		}
		content.ForEach(func(_, block gjson.Result) bool {
			switch block.Get("type").String() {
			case "tool_use":
				add(block.Get("name"))
			case "tool_addition", "tool_removal":
				add(changedToolName(block))
			case "tool_result", "tool_search_tool_result":
				refs := block.Get("content")
				if !refs.IsArray() {
					refs = block.Get("content.tool_references")
				}
				if refs.IsArray() {
					refs.ForEach(func(_, ref gjson.Result) bool {
						if ref.Get("type").String() == "tool_reference" {
							add(ref.Get("tool_name"))
						}
						return true
					})
				}
			}
			return true
		})
		return true
	})
	if len(edits) == 0 {
		return ApplyToolsLastCacheBreakpoint(body)
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	capacity := len(body)
	for _, edit := range edits {
		capacity += len(edit.value) - (edit.end - edit.start)
	}
	out := make([]byte, 0, capacity)
	pos := 0
	for _, edit := range edits {
		if edit.start < pos {
			continue
		}
		out = append(out, body[pos:edit.start]...)
		out = append(out, edit.value...)
		pos = edit.end
	}
	out = append(out, body[pos:]...)
	return ApplyToolsLastCacheBreakpoint(out)
}

// changedToolName returns the name in a tool_addition or tool_removal block that
// has to match the tools list: a reference to a listed tool, or an added
// definition of a tool that the list may already hold.
func changedToolName(block gjson.Result) gjson.Result {
	tool := block.Get("tool")
	switch tool.Get("type").String() {
	case "tool_reference":
		return tool.Get("name")
	case "tool_definition":
		if block.Get("type").String() == "tool_addition" && ShouldMimicToolName(tool.Get("definition.type").String()) {
			return tool.Get("definition.name")
		}
	}
	return gjson.Result{}
}
