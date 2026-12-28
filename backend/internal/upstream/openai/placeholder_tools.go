package openai

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// placeholder_tools.go removes empty entries that some clients send next to
// real tools. The upstream rejects the whole request for one such entry.

// placeholderToolType reports a declared type that names no tool.
func placeholderToolType(name string) bool {
	name = strings.TrimSpace(name)
	return name == "" || strings.EqualFold(name, "none") || strings.EqualFold(name, "null")
}

// DropPlaceholderTools removes null tools and tools whose type is null, empty or
// "none". A tool without a type field can be a legacy declaration, so it stays.
func DropPlaceholderTools(body []byte) ([]byte, bool, error) {
	tools := wirejson.ParseView(body).Get("tools")
	if !tools.IsArray() {
		return body, false, nil
	}
	var kept bytes.Buffer
	dropped := false
	tools.ForEach(func(_, tool gjson.Result) bool {
		kind := tool.Get("type")
		if tool.Type == gjson.Null || kind.Exists() && (kind.Type == gjson.Null || kind.Type == gjson.String && placeholderToolType(kind.Str)) {
			dropped = true
			return true
		}
		if kept.Len() > 0 {
			kept.WriteByte(',')
		}
		kept.WriteString(tool.Raw)
		return true
	})
	if !dropped {
		return body, false, nil
	}
	updated, err := sjson.SetRawBytes(body, "tools", append(append([]byte{'['}, kept.Bytes()...), ']'))
	if err != nil {
		return body, false, fmt.Errorf("remove placeholder Responses tools: %w", err)
	}
	return updated, true, nil
}
