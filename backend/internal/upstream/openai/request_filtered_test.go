package openai

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// request_filtered_test.go verifies the filtered error grammar and replay-safe body matrix.

func TestIsOpenAIRequestFiltered(t *testing.T) {
	for _, body := range []string{
		`{"error":{"code":"request_filtered"}}`,
		`{"error":{"code":"request_rejected","type":"new_api_error","param":"","message":"请求被策略拒绝 (code: request_filtered) (request id: example123)"}}`,
		`{"error":{"code":"request_filtered","type":"invalid_request_error","param":null,"message":"Request filtered"}}`,
		`{"error":{"type":"new_api_error","message":"请求被策略拒绝 (code: request_filtered) (request id: example123)"}}`,
		`{"error":{"type":"new_api_error","message":"请求被策略拒绝 (code: request_filtered)"}}`,
		`{"error":{"type":"new_api_error","message":"Request filtered (code: request_filtered)"}}`,
		`{"error":{"code":"request_filtered","type":"invalid_request_error","message":"request_filtered"}}`,
		`{"error":{"code":"request_filtered","message":"请求被策略拒绝"}}`,
	} {
		require.True(t, IsOpenAIRequestFiltered([]byte(body)), body)
	}
	for _, body := range []string{
		`{"error":{"message":"request_filtered"}}`,
		`{"error":{"code":"request_rejected","type":"new_api_error","param":"","message":"请求被策略拒绝 (code: content_filter)"}}`,
		`{"error":{"code":"request_rejected","type":"new_api_error","param":"","message":"请求被策略拒绝 (code: request_filtered) extra"}}`,
		`{"error":{"code":"request_rejected","type":"invalid_request_error","param":"","message":"请求被策略拒绝 (code: request_filtered)"}}`,
		`{"error":{"code":"request_rejected","type":"new_api_error"}}`,
		`{"error":{"type":"invalid_request_error","message":"请求被策略拒绝 (code: request_filtered)"}}`,
		`{"error":{"type":"new_api_error","message":"请求被策略拒绝 (code: request_filtered)."}}`,
		`{"error":{"type":"new_api_error","message":"请求被策略拒绝 (code: request_filtered) (request id: example123) extra"}}`,
		`{"error":{"type":"new_api_error","message":"请求被策略拒绝 (code: request_filtered) (request id: )"}}`,
		`{"error":{"type":"new_api_error","message":"请求被策略拒绝 (code: request_filtered)","code":"cyber_policy"}}`,
		`{"error":{"code":"request_filtered","code":"content_filter"}}`,
		`{"error":{"code":"request_filtered","type":"content_policy_violation"}}`,
		`{"error":{"code":"request_filtered","message":"content moderation failed"}}`,
		`{"error":{"code":"request_filtered","message":"上下文超长"}}`,
		`{"error":{"type":"new_api_error","message":"内容审核失败 (code: request_filtered)"}}`,
		`{"error":{"code":"request_filtered","param":"input"}}`,
		`{"error":{"code":"request_filtered"},"code":"cyber_policy"}`,
		`{"error":{"code":"request_filtered","extra":true}}`,
		`{"error":{"code":123}}`,
		`{"error":"request_filtered"}`,
		`{"error":{"code":"request_filtered"}} trailing`,
		`not json`,
		``,
	} {
		require.False(t, IsOpenAIRequestFiltered([]byte(body)), body)
	}
}

func TestIsOpenAIRequestFilteredReplaySafe(t *testing.T) {
	valid := []string{
		`{"model":"gpt-5.1","input":"hello"}`,
		`{"input":""}`,
		`{"model":"example","store":false,"input":[{"role":"user","content":[{"type":"input_text","text":"hello"}]}]}`,
		`{"model":"gpt-5.1","input":[{"role":"system","content":"be brief"},{"role":"assistant","type":"message","content":"ok"}],"instructions":"sys","stream":true,"temperature":0.5,"top_p":1,"max_output_tokens":64,"reasoning":{"effort":"low","summary":"auto"},"text":{"verbosity":"low"},"service_tier":"default","prompt_cache_key":"pk"}`,
	}
	for _, raw := range valid {
		require.True(t, IsOpenAIRequestFilteredReplaySafe([]byte(raw), false), raw)
	}
	for _, raw := range []string{
		`{"input":"hello","previous_response_id":"resp_one"}`,
		`{"input":"hello","model":"gpt-image-1"}`,
		`{"input":"hello","model":"gpt-image-2.5"}`,
		`{"input":"hello","conversation":"conv_one"}`,
		`{"input":"hello","background":true}`,
		`{"input":"hello","instructions":{"encrypted_content":"opaque"}}`,
		`{"input":"hello","client_metadata":{"user":"example"}}`,
		`{"input":"hello","tools":[{"type":"file_search"}]}`,
		`{"input":[{"type":"reasoning","encrypted_content":"opaque"}]}`,
		`{"input":[{"type":"item_reference","id":"msg_one"}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_file","file_id":"file_one"}]}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_image","image_url":"https://x"}]}]}`,
		`{"input":[{"role":"assistant","content":"hello","id":"msg_one"}]}`,
		`{"input":[{"role":"tool","content":"x"}]}`,
		`{"input":[{"type":"function_call","role":"user","content":"x"}]}`,
		`{"input":"hello","input":[{"type":"function_call_output"}]}`,
		`{"input":[]}`,
		`{"input":[{"role":"user","content":[]}]}`,
		`{"input":"hello","store":true}`,
		`{"input":"hello","store":null}`,
		`{"input":"hello","stream":"false"}`,
		`{"input":"hello","max_output_tokens":"10"}`,
		`{"input":"hello","reasoning":{"effort":"low","context":"opaque"}}`,
		`{"input":"hello","reasoning":"low"}`,
		`{"input":"hello","text":{"format":{"type":"json_schema"}}}`,
		`{"input":"hello"} trailing`,
		`[]`,
	} {
		require.False(t, IsOpenAIRequestFilteredReplaySafe([]byte(raw), false), raw)
	}
	require.False(t, IsOpenAIRequestFilteredReplaySafe([]byte(`{"model":"gpt-5.1","input":"hello"}`), true))
}
