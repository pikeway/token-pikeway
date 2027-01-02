package pikewayloop

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

// wandering is a loop whose rounds differ by a word or two.
var wandering = strings.Repeat("Now.\n\nWriting.\n\nGo.\n\nLet me write.\n\nOK.\n\nHere.\n\nProduce.\n\nNow.\n\nWriting.\n\nFinal.\n\nGo.\n\nLet me write.\n\nOK.\n\nProducing.\n\n", 30)

// feed streams text in pieces that cut words and lines anywhere.
func feed(r *Reply, text string, event func(string) any) (Trip, bool) {
	random := rand.New(rand.NewSource(7))
	for text != "" {
		n := min(1+random.Intn(7), len(text))
		for n < len(text) && !utf8.RuneStart(text[n]) {
			n++
		}
		body, _ := json.Marshal(event(text[:n]))
		if trip, looped := r.Event(body); looped {
			return trip, true
		}
		text = text[n:]
	}
	return Trip{}, false
}

func chatDelta(field string) func(string) any {
	return func(s string) any {
		return map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{field: s}}}}
	}
}

func chatArguments(index int) func(string) any {
	return func(s string) any {
		call := map[string]any{"index": index, "function": map[string]any{"arguments": s}}
		return map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{call}}}}}
	}
}

func TestReply_FindsLoops(t *testing.T) {
	var prelude strings.Builder
	for i := range 200 {
		fmt.Fprintf(&prelude, "Step %d reads file number%c and continues.\n", i, 'a'+rune(i%26))
	}
	var block strings.Builder
	for i := range 30 {
		fmt.Fprintf(&block, "- check the part called %s of the plan\n", strings.Repeat(string('a'+rune(i%26)), 2+i/26))
	}
	for _, tc := range []struct{ name, text, kind string }{
		{"wandering lines", wandering, "few"},
		{"sentences on one line", strings.ReplaceAll(wandering, "\n\n", " "), "few"},
		{"Chinese sentences", strings.Repeat("好。现在写。开始。让我写。好的。这里。输出。现在写。最终。开始。", 60), "few"},
		{"long exact block", prelude.String() + strings.Repeat(block.String(), 8), "cycle"},
		{"one word without a break", strings.Repeat("mcp ", 5000), "unbroken"},
		{"no spaces", strings.Repeat("mcp", 6000), "unbroken"},
		{"long round without a break", strings.Repeat("and then I will check the config file again before I edit the loader so that ", 300), "unbroken"},
		{"Chinese without a break", strings.Repeat("我需要再仔细检查一下这个配置文件的内容，然后再修改它，", 300), "unbroken"},
		{"tags around one number", strings.Repeat("<tr>\n<td>\n42\n</td>\n</tr>\n", 120), "few"},
	} {
		for _, channel := range []struct{ field, want string }{{"content", Text}, {"reasoning_content", Reasoning}} {
			t.Run(tc.name+" in "+channel.want, func(t *testing.T) {
				trip, looped := feed(&Reply{}, tc.text, chatDelta(channel.field))
				require.True(t, looped)
				require.Equal(t, channel.want, trip.Channel)
				require.Equal(t, tc.kind, trip.Kind)
			})
		}
	}
}

func TestReply_LeavesOrdinaryOutputAlone(t *testing.T) {
	lines := func(n int, line func(int) string) string {
		var out strings.Builder
		for i := range n {
			_, _ = out.WriteString(line(i) + "\n")
		}
		return out.String()
	}
	for name, text := range map[string]string{
		"table":             lines(600, func(i int) string { return fmt.Sprintf("| item %d | %d | yes |", i, i*i) }),
		"HTML with data":    lines(600, func(i int) string { return fmt.Sprintf("<tr>\n<td>\n%d\n</td>\n</tr>", i*7) }),
		"JSON objects":      lines(400, func(i int) string { return fmt.Sprintf("  {\n    \"id\": %d,\n    \"ok\": true\n  },", i) }),
		"numbers":           lines(3000, func(i int) string { return "0.00, 0.00, 0.00" }),
		"rules and braces":  strings.Repeat("-----\n}\n{\n", 800),
		"log":               lines(900, func(i int) string { return fmt.Sprintf("12:%02d:%02d INFO request %d done", i/60, i%60, i) }),
		"long list":         lines(500, func(i int) string { return fmt.Sprintf("%d. Check it.", i) }),
		"a hundred repeats": strings.Repeat("Hello!\n", 100),
		"long line of prose": strings.Repeat("x", 10) + lines(1, func(int) string {
			return strings.Join(strings.Fields(lines(3000, func(i int) string { return fmt.Sprintf("word%c%c", 'a'+rune(i%26), 'a'+rune(i/26%26)) })), " ")
		}),
		"assertions": lines(400, func(i int) string {
			return fmt.Sprintf("func TestCase%d(t *testing.T) {\n\trequire.NoError(t, err)\n\trequire.Equal(t, %d, got)\n}", i, i)
		}),
	} {
		t.Run(name, func(t *testing.T) {
			trip, looped := feed(&Reply{}, text, chatDelta("content"))
			require.False(t, looped, "%+v", trip)
		})
	}
}

func TestReply_ToolCallArguments(t *testing.T) {
	t.Run("blank space", func(t *testing.T) {
		trip, looped := feed(&Reply{}, `{"code":"a`+strings.Repeat(`\n\t  `, 9000), chatArguments(0))
		require.True(t, looped)
		require.Equal(t, Trip{Channel: ToolCall, Kind: "blank", Window: blankArguments}, trip)
	})
	t.Run("repeated block", func(t *testing.T) {
		trip, looped := feed(&Reply{}, `{"code":"`+strings.Repeat(`  await page.click(button);\n  await page.waitFor(result);\n`, 600), chatArguments(0))
		require.True(t, looped)
		require.Equal(t, "cycle", trip.Kind)
	})
	t.Run("large file", func(t *testing.T) {
		var code strings.Builder
		for i := range 4000 {
			fmt.Fprintf(&code, `\tcase %d:\n\t\treturn handler%d(ctx)\n`, i, i)
		}
		_, looped := feed(&Reply{}, `{"code":"`+code.String()+`"}`, chatArguments(0))
		require.False(t, looped)
	})
	t.Run("separate calls", func(t *testing.T) {
		reply := &Reply{}
		for i := range 200 {
			_, looped := feed(reply, strings.Repeat(`  retry the request now\n`, 20), chatArguments(i))
			require.False(t, looped)
		}
	})
}

func TestReply_ReadsEveryProtocol(t *testing.T) {
	for name, event := range map[string]func(string) any{
		"messages text": func(s string) any {
			return map[string]any{"type": "content_block_delta", "delta": map[string]any{"type": "text_delta", "text": s}}
		},
		"messages thinking": func(s string) any {
			return map[string]any{"type": "content_block_delta", "delta": map[string]any{"type": "thinking_delta", "thinking": s}}
		},
		"responses text":      func(s string) any { return map[string]any{"type": "response.output_text.delta", "delta": s} },
		"responses reasoning": func(s string) any { return map[string]any{"type": "response.reasoning_summary_text.delta", "delta": s} },
		"gemini": func(s string) any {
			return map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{map[string]any{"text": s}}}}}}
		},
		"gemini thought": func(s string) any {
			return map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{map[string]any{"text": s, "thought": true}}}}}}
		},
		"messages arguments": func(s string) any {
			return map[string]any{"type": "content_block_delta", "delta": map[string]any{"type": "input_json_delta", "partial_json": s}}
		},
		"responses arguments": func(s string) any {
			return map[string]any{"type": "response.function_call_arguments.delta", "delta": s}
		},
		"responses input": func(s string) any { return map[string]any{"type": "response.custom_tool_call_input.delta", "delta": s} },
	} {
		t.Run(name, func(t *testing.T) {
			text := strings.Repeat("the same words come again and again\n", 1100)
			if strings.HasSuffix(name, "arguments") {
				text = strings.ReplaceAll(text, "\n", `\n`)
			}
			_, looped := feed(&Reply{}, text, event)
			require.True(t, looped)
		})
	}
}
