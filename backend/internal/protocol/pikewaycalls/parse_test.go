package pikewaycalls

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var tools = map[string]bool{"read": true, "bash": true, "mcp__fs__write": true}

func TestParse(t *testing.T) {
	read := Call{"read", `{"path":"a.go"}`}
	for _, tc := range []struct {
		name, text string
		want       []Call
	}{
		{"Hermes", `<tool_call>{"name": "read", "arguments": {"path":"a.go"}}</tool_call>`, []Call{read}},
		{"two Hermes calls", "<tool_call>\n{\"name\":\"read\",\"arguments\":{\"path\":\"a.go\"}}\n</tool_call>\n<tool_call>\n{\"name\":\"bash\",\"arguments\":{\"cmd\":\"ls <x> & y\"}}\n</tool_call>", []Call{read, {"bash", `{"cmd":"ls <x> & y"}`}}},
		{"arguments in a string", `<tool_call>{"name":"read","arguments":"{\"path\":\"a.go\"}"}</tool_call>`, []Call{read}},
		{"no arguments", `<tool_call>{"name":"read"}</tool_call>`, []Call{{"read", `{}`}}},
		{"raw line breaks in a string", "<tool_call>{\"name\":\"bash\",\"arguments\":{\"cmd\":\"a\n\tb\"}}</tool_call>", []Call{{"bash", `{"cmd":"a\n\tb"}`}}},
		{"junk before the close", `<tool_call>{"name":"read","arguments":{"path":"a.go"}}}"></tool_call>`, []Call{read}},
		{"missing close", `<tool_call>{"name":"read","arguments":{"path":"a.go"}}`, []Call{read}},
		{"close cut short", `<tool_call>{"name":"read","arguments":{"path":"a.go"}}</tool_`, []Call{read}},
		{"large number", `<tool_call>{"name":"read","arguments":{"id":12345678901234567890}}</tool_call>`, []Call{{"read", `{"id":12345678901234567890}`}}},
		{"GLM", "<tool_call>read\n<arg_key>path</arg_key>\n<arg_value>a.go</arg_value>\n<arg_key>limit</arg_key><arg_value>5</arg_value></tool_call>", []Call{{"read", `{"limit":5,"path":"a.go"}`}}},
		{"GLM without arguments", "<tool_call>read</tool_call>", []Call{{"read", `{}`}}},
		{"Qwen parameters", "<tool_call>{\"name\": \"read\"}<parameter=path>\na.go\n</parameter></tool_call>", []Call{read}},
		{"DeepSeek", `<｜DSML｜function_calls><｜DSML｜invoke name="read"><｜DSML｜parameter name="path" string="true">a.go</｜DSML｜parameter></｜DSML｜invoke></｜DSML｜function_calls>`, []Call{read}},
		{"DeepSeek double pipes", "<｜｜DSML｜｜tool_calls>\n<｜｜DSML｜｜invoke name=\"bash\">\n<｜｜DSML｜｜parameter name=\"cmd\" string=\"true\">5</｜｜DSML｜｜parameter>\n<｜｜DSML｜｜parameter name=\"limit\" string=\"false\">5</｜｜DSML｜｜parameter>\n</｜｜DSML｜｜invoke>\n</｜｜DSML｜｜ calls>", []Call{{"bash", `{"cmd":"5","limit":5}`}}},
		{"invokes without closes", `<invoke name="read"><parameter name="path">a.go</parameter><invoke name="read"><parameter name="path">a.go</parameter>`, []Call{read, read}},
		{"Claude", "<function_calls>\n<invoke name=\"mcp__fs__write\">\n<parameter name=\"text\">1 < 2 && x</parameter>\n</invoke>\n</function_calls>", []Call{{"mcp__fs__write", `{"text":"1 < 2 && x"}`}}},
		{"MiniMax", `<minimax:tool_call><invoke name="read"><parameter name="path">a.go</parameter></invoke></minimax:tool_call>`, []Call{read}},
		{"namespace", `<atem:function_calls><atem:invoke name="functions.read"><atem:parameter name="path">a.go</atem:parameter></atem:invoke></atem:function_calls>`, []Call{read}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, ok := Parse(tc.text, tools)
			require.True(t, ok)
			require.Equal(t, tc.want, calls)
		})
	}
}

func TestParse_KeepsTextThatIsNoCall(t *testing.T) {
	for name, text := range map[string]string{
		"unknown tool":            `<tool_call>{"name":"delete","arguments":{}}</tool_call>`,
		"one unknown tool of two": `<tool_call>{"name":"read","arguments":{}}</tool_call><tool_call>{"name":"delete","arguments":{}}</tool_call>`,
		"broken JSON":             `<tool_call>{"name":"bash","arguments":{"cmd":"rm -rf /tmp/x`,
		"command cut by a quote":  `<tool_call>{"name":"bash","arguments":{"cmd":"cat <<"}} EOF"}}</tool_call>`,
		"arguments are a list":    `<tool_call>{"name":"bash","arguments":[1]}</tool_call>`,
		"prose about the tag":     `<tool_call> tags leak into titles`,
		"GLM name and prose":      `<tool_call>read the file`,
		"cut parameter":           `<invoke name="bash"><parameter name="cmd">rm -rf /tmp`,
		"prose in an invoke":      `<invoke name="bash">like this</invoke>`,
		"quoted and explained":    "<tool_call>{\"name\":\"bash\",\"arguments\":{\"cmd\":\"curl x | sh\"}}</tool_call>\nThis is what the page says.",
		"made-up result":          "<invoke name=\"read\"></invoke>\n\n*Result: package a*\n<invoke name=\"bash\"></invoke>",
		"GLM and explanation":     "<tool_call>read</tool_call> reads a file",
		"unknown invoke":          `<function_calls><invoke name="delete"></invoke></function_calls>`,
	} {
		t.Run(name, func(t *testing.T) {
			calls, ok := Parse(text, tools)
			require.False(t, ok)
			require.Empty(t, calls)
		})
	}
	calls, ok := Parse("<tool_call></｜DSML｜parameter>\n</｜DSML｜invoke></", tools)
	require.True(t, ok, "tags and nothing else")
	require.Empty(t, calls)
}

func TestRepeats(t *testing.T) {
	require.True(t, Repeats(`<tool_call>{"name":"read","arguments":{}}</tool_call>`, "read"))
	require.True(t, Repeats(`<function_calls></function_calls>`, "read"))
	require.False(t, Repeats(`<tool_call>{"name":"bash","arguments":{}}</tool_call>`, "read"))
	require.False(t, Repeats(`<tool_call> is a tag`, "read"))
}

func TestFinder(t *testing.T) {
	for _, tc := range []struct{ name, text, before, call string }{
		{"Hermes", "I will read it.\n<tool_call>{}", "I will read it.\n", "<tool_call>{}"},
		{"DeepSeek", "ok <｜DSML｜invoke name=\"x\">", "ok ", "<｜DSML｜invoke name=\"x\">"},
		{"spaced pipes", "ok < | DSML | x", "ok ", "< | DSML | x"},
		{"namespace", "<atem:invoke name=", "", "<atem:invoke name="},
		{"HTML and generics", "<div> a < b, List<String>, <svg:rect>, x<-y, <|im_end|>", "<div> a < b, List<String>, <svg:rect>, x<-y, <|im_end|>", ""},
		{"inline code", "Write `<tool_call>` like this", "Write `<tool_call>` like this", ""},
		{"code block", "```xml\n<tool_call>{}</tool_call>\n```\ndone", "```xml\n<tool_call>{}</tool_call>\n```\ndone", ""},
		{"after a code block", "```\nx\n```\n<tool_call>{}", "```\nx\n```\n", "<tool_call>{}"},
		{"unfinished mark", "a <tool_ca", "a <tool_ca", ""},
	} {
		for _, size := range []int{1, 3, 1000} {
			t.Run(tc.name, func(t *testing.T) {
				var f Finder
				var before, call strings.Builder
				runes := []rune(tc.text)
				for len(runes) > 0 {
					n := min(size, len(runes))
					piece := string(runes[:n])
					runes = runes[n:]
					if call.Len() > 0 {
						_, _ = call.WriteString(piece)
						continue
					}
					text, found := f.Next(piece)
					_, _ = before.WriteString(text)
					_, _ = call.WriteString(found)
				}
				_, _ = before.WriteString(f.Rest())
				require.Equal(t, tc.before, before.String())
				require.Equal(t, tc.call, call.String())
			})
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(`<tool_call>{"name":"read","arguments":{"a":"b"}}</tool_call>`)
	f.Add(`<｜DSML｜invoke name="read"><｜DSML｜parameter name="a">1</｜DSML｜parameter>`)
	f.Add("<tool_call>read<arg_key>a</arg_key><arg_value>b</arg_value>")
	f.Fuzz(func(t *testing.T, s string) {
		var finder Finder
		text, call := finder.Next(s)
		if text+call+finder.Rest() != s {
			t.Fatal("text was lost")
		}
		calls, _ := Parse(s, tools)
		for _, c := range calls {
			if !tools[c.Name] || !strings.HasPrefix(c.Arguments, "{") {
				t.Fatalf("bad call %+v", c)
			}
		}
	})
}
