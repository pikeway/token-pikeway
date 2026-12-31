package openai

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// completions_test.go checks the legacy Completions conversion in both
// directions.

// TestConvertCompletionsRequest keeps equivalent parameters and the exact prompt.
func TestConvertCompletionsRequest(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"minimal": {
			body: `{"model":"gpt-5","prompt":"Say <hi>\n"}`,
			want: `{"model":"gpt-5","messages":[{"role":"user","content":"Say <hi>\n"}]}`,
		},
		"parameters": {
			body: `{"prompt":"x","model":"m","max_tokens":7,"temperature":0.10,"top_p":1,"n":2,"stream":true,"stream_options":{"include_usage":true},"stop":["a"],"seed":1,"user":"u","presence_penalty":0.5,"frequency_penalty":-0.5,"logit_bias":{"50256":-100}}`,
			want: `{"model":"m","max_tokens":7,"temperature":0.10,"top_p":1,"n":2,"stream":true,"stream_options":{"include_usage":true},"stop":["a"],"seed":1,"user":"u","presence_penalty":0.5,"frequency_penalty":-0.5,"logit_bias":{"50256":-100},"messages":[{"role":"user","content":"x"}]}`,
		},
		"defaults": {
			body: `{"model":"m","prompt":" ","suffix":"","echo":false,"best_of":1,"logprobs":null,"max_tokens":null}`,
			want: `{"model":"m","messages":[{"role":"user","content":" "}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ConvertCompletionsRequest([]byte(tc.body))
			require.NoError(t, err)
			require.Equal(t, tc.want, string(got))
		})
	}
}

// TestConvertCompletionsRequestRejects refuses what Chat cannot reproduce.
func TestConvertCompletionsRequestRejects(t *testing.T) {
	for name, tc := range map[string]struct{ body, message string }{
		"missing prompt": {`{"model":"m"}`, "prompt is required"},
		"null prompt":    {`{"model":"m","prompt":null}`, "prompt is required"},
		"empty prompt":   {`{"model":"m","prompt":""}`, "prompt must not be empty"},
		"number prompt":  {`{"model":"m","prompt":1}`, "prompt must be a string"},
		"prompt array":   {`{"model":"m","prompt":["a","b"]}`, "prompt arrays"},
		"one prompt":     {`{"model":"m","prompt":["a"]}`, "prompt arrays"},
		"empty array":    {`{"model":"m","prompt":[]}`, "prompt arrays"},
		"token array":    {`{"model":"m","prompt":[1,2]}`, "token arrays"},
		"suffix":         {`{"model":"m","prompt":"a","suffix":"b"}`, "suffix"},
		"echo":           {`{"model":"m","prompt":"a","echo":true}`, "echo"},
		"logprobs":       {`{"model":"m","prompt":"a","logprobs":0}`, "logprobs"},
		"best_of":        {`{"model":"m","prompt":"a","best_of":2}`, "best_of"},
		"messages":       {`{"model":"m","prompt":"a","messages":[]}`, "messages"},
		"tools":          {`{"model":"m","prompt":"a","tools":[]}`, "tools"},
		"unknown":        {`{"model":"m","prompt":"a","top_k":4}`, "top_k"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ConvertCompletionsRequest([]byte(tc.body))
			require.ErrorContains(t, err, tc.message)
		})
	}
}

// TestConvertChatToCompletions covers complete results, stream chunks and
// payloads that must stay unchanged.
func TestConvertChatToCompletions(t *testing.T) {
	for name, tc := range map[string]struct{ payload, want string }{
		"result": {
			payload: `{"id":"c1","object":"chat.completion","created":7,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"a<b>é"},"logprobs":null,"finish_reason":"stop"},{"index":1,"message":{"content":"two"},"finish_reason":"length"}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`,
			want:    `{"object":"text_completion","id":"c1","created":7,"model":"m","choices":[{"index":0,"text":"a<b>é","logprobs":null,"finish_reason":"stop"},{"index":1,"text":"two","logprobs":null,"finish_reason":"length"}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`,
		},
		"chunk":      {`{"object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`, `{"object":"text_completion","choices":[{"index":0,"text":"hi","logprobs":null,"finish_reason":null}]}`},
		"role chunk": {`{"choices":[{"delta":{"role":"assistant"}}]}`, `{"object":"text_completion","choices":[{"index":0,"text":"","logprobs":null,"finish_reason":null}]}`},
		"reasoning":  {`{"choices":[{"index":0,"delta":{"reasoning_content":"think","content":null}}]}`, `{"object":"text_completion","choices":[{"index":0,"text":"","logprobs":null,"finish_reason":null}]}`},
		"refusal":    {`{"choices":[{"index":0,"message":{"content":null,"refusal":"no"},"finish_reason":"stop"}]}`, `{"object":"text_completion","choices":[{"index":0,"text":"no","logprobs":null,"finish_reason":"stop"}]}`},
		"parts":      {`{"choices":[{"index":0,"message":{"content":[{"type":"text","text":"a<"},{"type":"text","text":"b"}]},"finish_reason":"stop"}]}`, `{"object":"text_completion","choices":[{"index":0,"text":"a<b","logprobs":null,"finish_reason":"stop"}]}`},
		"usage":      {`{"object":"chat.completion.chunk","choices":[],"usage":{"total_tokens":3}}`, `{"object":"text_completion","choices":[],"usage":{"total_tokens":3}}`},
		"error":      {`{"error":{"message":"x"}}`, ""},
		"done":       {`[DONE]`, ""},
		"partial":    {`{"choices":[`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got, converted := ConvertChatToCompletions([]byte(tc.payload))
			require.Equal(t, tc.want != "", converted)
			require.Equal(t, tc.want, string(got))
		})
	}
}
