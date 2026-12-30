package openai

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestChatChunksResponseKeepsChoicesToolsAndExtensions folds interleaved
// choices and tool calls, and checks that vendor fields and logprobs survive.
func TestChatChunksResponseKeepsChoicesToolsAndExtensions(t *testing.T) {
	body, err := ChatChunksResponse([][]byte{
		[]byte(`{"id":"c1","object":"chat.completion.chunk","created":1784211111,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":""},"logprobs":{"content":[{"token":"a"}]},"finish_reason":null}]}`),
		[]byte(`{"id":"c1","model":"m","choices":[{"index":1,"delta":{"content":"other","reasoning_content":"th"}},{"index":0,"delta":{"tool_calls":[{"index":0,"id":"a","type":"function","function":{"name":"f","arguments":"{\"x\""}}]}}]}`),
		[]byte(`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"b","type":"function","function":{"name":"g","arguments":"{\"y\":2}"}}]},"logprobs":{"content":[{"token":"b"}]}}]}`),
		[]byte(`{"id":"c1","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"","function":{"name":"","arguments":":1}"}}]}},{"index":1,"delta":{"reasoning_content":"ink"},"finish_reason":"stop"}]}`),
		[]byte(`{"id":"c1","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":null}`),
		[]byte(`{"id":"c1","model":"m","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":4},"vendor":{"k":1}}`),
	})
	require.NoError(t, err)
	require.JSONEq(t, `{"id":"c1","object":"chat.completion","created":1784211111,"model":"m","vendor":{"k":1},
		"usage":{"prompt_tokens":3,"completion_tokens":4},"choices":[
		{"index":0,"finish_reason":"tool_calls","logprobs":{"content":[{"token":"a"},{"token":"b"}]},"message":{"role":"assistant","content":"","tool_calls":[
			{"id":"a","type":"function","function":{"name":"f","arguments":"{\"x\":1}"}},
			{"id":"b","type":"function","function":{"name":"g","arguments":"{\"y\":2}"}}]}},
		{"index":1,"finish_reason":"stop","message":{"role":"assistant","content":"other","reasoning_content":"think"}}]}`, string(body))
}

// TestChatChunksResponseSeparatesCallsSharingAnIndex covers relays that label
// every parallel call with index 0, and rejects a stream without choices.
func TestChatChunksResponseSeparatesCallsSharingAnIndex(t *testing.T) {
	body, err := ChatChunksResponse([][]byte{
		[]byte(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"f","arguments":"{}"}},{"index":0,"id":"b","function":{"name":"g","arguments":"{\"y\""}}]}}]}`),
		[]byte(`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":":2}"}}]},"finish_reason":"tool_calls"}]}`),
	})
	require.NoError(t, err)
	require.JSONEq(t, `{"object":"chat.completion","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[
		{"id":"a","function":{"name":"f","arguments":"{}"}},{"id":"b","function":{"name":"g","arguments":"{\"y\":2}"}}]}}]}`, string(body))

	_, err = ChatChunksResponse([][]byte{[]byte(`{"choices":[],"usage":{}}`)})
	require.Error(t, err)
}
