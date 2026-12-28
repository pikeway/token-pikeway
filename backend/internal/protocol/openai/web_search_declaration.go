package openai

import (
	"strings"

	"github.com/tidwall/gjson"
)

// DeclaresWebSearch reports whether a Responses request offers hosted web
// search, in its tools or in an additional_tools input item.
func DeclaresWebSearch(body []byte) bool {
	fields := gjson.GetManyBytes(body, "tools", "input")
	if declaresWebSearch(fields[0]) {
		return true
	}
	found := false
	if fields[1].IsArray() {
		fields[1].ForEach(func(_, item gjson.Result) bool {
			found = item.Get("type").Str == "additional_tools" && declaresWebSearch(item.Get("tools"))
			return !found
		})
	}
	return found
}

func declaresWebSearch(tools gjson.Result) bool {
	found := false
	if tools.IsArray() {
		tools.ForEach(func(_, tool gjson.Result) bool {
			found = strings.HasPrefix(tool.Get("type").Str, "web_search")
			return !found
		})
	}
	return found
}
