package pikeway

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSplitConversationRequest(t *testing.T) {
	img := strings.Repeat("QUJD", 2000)
	turn1 := `{"model":"m","system":"sys","tools":[{"name":"t"}],"messages":[
		{"role":"user","content":[{"type":"text","text":"<system-reminder>x</system-reminder>"},{"type":"text","text":"\u4f60\u597d <b>","cache_control":{"type":"ephemeral"}}]}]}`
	turn2 := `{"model":"m","system":"sys","tools":[{"name":"t"}],"messages":[
		{"role":"user","content":[{"type":"text","text":"<system-reminder>x</system-reminder>"},{"type":"text","text":"你好 <b>"}]},
		{"role":"assistant","content":"hi"},
		{"role":"user","content":[{"type":"tool_result","content":"secret"},{"type":"image","source":{"type":"base64","data":"` + img + `"}}]}]}`
	a, b := SplitConversationRequest([]byte(turn1)), SplitConversationRequest([]byte(turn2))
	require.Equal(t, "你好 <b>", a.Preview)
	require.Equal(t, "你好 <b>", b.Preview) // the tool result is not something the user typed
	require.NotEmpty(t, a.Key)
	require.Equal(t, a.Key, b.Key)
	require.Equal(t, a.Parts.Items[0], b.Parts.Items[0]) // moving cache_control does not duplicate it
	require.Equal(t, a.Parts.Fields, b.Parts.Fields)
	require.JSONEq(t, `{"model":"m"}`, a.Envelope)
	last := b.Blobs[b.Parts.Items[2]]
	require.NotContains(t, last, img)
	require.Contains(t, last, "file data not stored")

	require.Equal(t, "not json", SplitConversationRequest([]byte("not json")).Envelope)
	require.Equal(t, "hello", SplitConversationRequest([]byte(`{"input":"hello"}`)).Preview)
}

// Antigravity and Gemini clients send contents/parts.
func TestSplitConversationRequest_Gemini(t *testing.T) {
	r := SplitConversationRequest([]byte(`{"systemInstruction":{"parts":[{"text":"SYS"}]},"labels":{"cascade_id":"CID"},
		"tools":[{"functionDeclarations":[{"name":"f"}]}],"contents":[{"role":"user","parts":[{"text":"first"}]},
		{"role":"model","parts":[{"functionCall":{"name":"f","args":{"x":1}}}]},
		{"role":"user","parts":[{"functionResponse":{"name":"f","response":{"o":"OUT"}}}]},
		{"role":"user","parts":[{"text":"second"}]}]}`))
	all := r.Envelope
	for _, b := range r.Blobs {
		all += b
	}
	for _, want := range []string{"SYS", "CID", "functionDeclarations", "first", "functionCall", "OUT", "second"} {
		require.Contains(t, all, want)
	}
	require.Equal(t, "second", r.Preview)
	require.Len(t, r.Parts.Items, 4)
	require.NotEmpty(t, r.Key)
}

func TestReadableConversationResponse(t *testing.T) {
	sse := `event: message_start
data: {"type":"message_start","message":{"id":"m1","role":"assistant","content":[],"usage":{"input_tokens":3}}}

data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}
data: {"type":"ping"}
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"你"}}
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"好"}}
data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","name":"ls","input":{}}}
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"p\":"}}
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"1}"}}
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":9}}
`
	require.JSONEq(t, `{"id":"m1","role":"assistant","stop_reason":"tool_use","usage":{"input_tokens":3,"output_tokens":9},
		"content":[{"type":"text","text":"你好"},{"type":"tool_use","name":"ls","input":{"p":1}}]}`,
		ReadableConversationResponse([]byte(sse)))
	require.Equal(t, `{"error":"x"}`, ReadableConversationResponse([]byte(`{"error":"x"}`)))
}
