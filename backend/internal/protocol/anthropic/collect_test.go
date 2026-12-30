package anthropic

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMessageCollector folds thinking, text and two tool calls into one message,
// and refuses streams that stop early or leave a tool input unfinished.
func TestMessageCollector(t *testing.T) {
	events := []string{
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[],"stop_reason":null,"usage":{"input_tokens":7,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hm"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"ping"}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"a","name":"f","input":{}}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"x\""}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":":1}"}}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"b","name":"g","input":{}}}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":9}}`,
		`{"type":"message_stop"}`,
	}
	collect := func(events []string) ([]byte, error) {
		var c MessageCollector
		for _, event := range events {
			require.NoError(t, c.Add([]byte(event)))
		}
		return c.Message()
	}
	body, err := collect(events)
	require.NoError(t, err)
	require.JSONEq(t, `{"id":"msg_1","type":"message","role":"assistant","model":"m","stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":7,"output_tokens":9},"content":[
		{"type":"thinking","thinking":"hm","signature":"sig"},{"type":"tool_use","id":"a","name":"f","input":{"x":1}},{"type":"tool_use","id":"b","name":"g","input":{}}]}`, string(body))

	_, err = collect(events[:9])
	require.ErrorIs(t, err, ErrIncompleteMessageStream)
	_, err = collect(append(append([]string{}, events[:8]...), events[10:]...))
	require.ErrorIs(t, err, ErrIncompleteMessageStream)
}
