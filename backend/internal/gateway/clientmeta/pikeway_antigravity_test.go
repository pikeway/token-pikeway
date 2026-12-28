package clientmeta

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/sjson"
)

// Trimmed from requests captured from agy 1.6.4.
const (
	agyUA   = "antigravity/cli/1.6.4 (aidev_client; os_type=linux; arch=amd64; cl=1051926885; auth_method=gateway)"
	agyBody = `{"contents":[{"role":"user","parts":[{"text":"<USER_REQUEST>\nhello\n</USER_REQUEST>"}]}],
"systemInstruction":{"role":"user","parts":[{"text":"<identity>\nYou are Antigravity, a powerful agentic AI assistant\n</identity>\nConversation ID: a2729894-484e-4e81-85b8-97d5b28d79e1\nArtifact Directory Path: /x"}]},
"tools":[{"functionDeclarations":[{"name":"read_file"}]}],
"labels":{"cascade_id":"a2729894-484e-4e81-85b8-97d5b28d79e1","client":"antigravity-cli","request_id":"badc9f77-fd6d-412f-b466-0771f7acd0e8-0","root_cascade_id":"a2729894-484e-4e81-85b8-97d5b28d79e1","trajectory_id":"badc9f77-fd6d-412f-b466-0771f7acd0e8"},
"generationConfig":{"maxOutputTokens":65536}}`
	agyKeyUA = "google-genai-sdk/1.85.0 gl-go/go1.28-20261220-RC00 cl/1049412699 +0066243b49 X:fieldtrack,boringcrypto,nogolistexportnewformat,noruntimecgopurego"
	hubUA    = "antigravity/hub/2.43.1 (aidev_client; os_type=linux; arch=amd64; cl=1051944599; auth_method=gateway)"
	agyTitle = `{"contents":[{"role":"user","parts":[{"text":"<message>\nhello\n</message>"}]}],
"systemInstruction":{"role":"user","parts":[{"text":"You are a conversation title generator. Write the title"}]},
"labels":{"client":"antigravity-cli"},"generationConfig":{"maxOutputTokens":1024}}`
	agySearch = `{"contents":[{"role":"user","parts":[{"text":"golang latest version"}]}],
"systemInstruction":{"role":"user","parts":[{"text":"You are a search engine bot."}]},
"tools":[{"googleSearch":{"enhancedContent":{"imageSearch":{"maxResultCount":5}}}}],
"labels":{"client":"antigravity-cli"},"generationConfig":{"candidateCount":1}}`
	agyCommandCheck = `{"contents":[{"role":"user","parts":[{"text":"<USER_REQUEST>\nClassify the following command."}]}],
"systemInstruction":{"role":"user","parts":[{"text":"You are a command safety adjudicator."}]},
"tools":[{"functionDeclarations":[{"name":"submit_verdict"}]}],
"labels":{"cascade_id":"cece621a-484e-4e81-85b8-97d5b28d79e1","client":"antigravity-cli","request_id":"232dbb03-fd6d-412f-b466-0771f7acd0e8-1","trajectory_id":"232dbb03-fd6d-412f-b466-0771f7acd0e8"}}`
	hubTitle = `{"contents":[{"role":"user","parts":[{"text":"hello"}]}],
"systemInstruction":{"role":"user","parts":[{"text":"You are a conversation title generator. The message provided"}]},
"labels":{"client":"antigravity-hub"},"generationConfig":{"thinkingConfig":{"thinkingLevel":"HIGH"}}}`
	hubPlugin = `{"contents":[{"role":"user","parts":[{"text":"hi"}]},{"role":"model","parts":[{"text":"hi"}]},{"role":"user","parts":[{"text":"go"}]}],
"tools":[{"functionDeclarations":[{"name":"foo"}]}],"labels":{"client":"antigravity-hub"}}`
)

func TestAntigravityClientMismatch(t *testing.T) {
	set := func(body, path string, v any) string {
		out, err := sjson.Set(body, path, v)
		require.NoError(t, err)
		return out
	}
	del := func(body, path string) string {
		out, err := sjson.Delete(body, path)
		require.NoError(t, err)
		return out
	}
	for _, tc := range []struct{ name, ua, body, want string }{
		{"cli", agyUA, agyBody, ""},
		{"documented ua", "antigravity/2.15.0 (aidev_client; auth_method=gateway)", agyBody, ""},
		{"acp ua", "antigravity/cli/1.6.4 (aidev_client; os_type=linux; auth_method=gateway; host_path=unknown/unknown)", agyBody, ""},
		{"subagent identity", agyUA, set(agyBody, "systemInstruction.parts.0.text", "<Identity>\nYou are a research subagent.\nConversation ID: a2729894-484e-4e81-85b8-97d5b28d79e1"), ""},
		{"title", agyUA, agyTitle, ""},
		{"web search", agyUA, agySearch, ""},
		{"auto mode command check", agyUA, agyCommandCheck, ""},
		{"desktop", hubUA, set(agyBody, "labels.client", "antigravity-hub"), ""},
		{"desktop title", hubUA, hubTitle, ""},
		{"desktop plugin", hubUA, hubPlugin, ""},
		{"gemini api key", agyKeyUA, del(agyBody, "labels"), ""},
		{"gemini api key, web search", agyKeyUA, del(agySearch, "labels"), ""},
		{"public go sdk", "google-genai-sdk/1.85.0 gl-go/go1.26.1", del(agyBody, "labels"), "user_agent"},
		{"unknown surface", "antigravity/ide/3.0.0 (aidev_client; a)", set(agyBody, "labels.client", "antigravity-ide"), ""},
		{"cli body, desktop ua", hubUA, agyBody, "labels.client"},
		{"desktop body, cli ua", agyUA, hubTitle, "labels.client"},
		{"script", "python-requests/2.32", agyBody, "user_agent"},
		{"ua inside another", "x antigravity/cli/1.6.4 (aidev_client; a)", agyBody, "user_agent"},
		{"ua only", agyUA, `{"contents":[{"parts":[{"text":"hi"}]}]}`, "labels.client"},
		{"bad cascade", agyUA, set(agyBody, "labels.cascade_id", "abc"), "labels.cascade_id"},
		{"no trajectory", agyUA, del(agyBody, "labels.trajectory_id"), "labels.trajectory_id"},
		{"request of another trajectory", agyUA, set(agyBody, "labels.request_id", "11111111-fd6d-412f-b466-0771f7acd0e8-0"), "labels.request_id"},
		{"request without sequence", agyUA, set(agyBody, "labels.request_id", "badc9f77-fd6d-412f-b466-0771f7acd0e8"), "labels.request_id"},
		{"prompt of another conversation", agyUA, set(agyBody, "labels.cascade_id", "11111111-484e-4e81-85b8-97d5b28d79e1"), "system.conversation_id"},
		{"not json", agyUA, `nope`, "labels.client"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, AntigravityClientMismatch(tc.ua, []byte(tc.body)))
		})
	}
}
