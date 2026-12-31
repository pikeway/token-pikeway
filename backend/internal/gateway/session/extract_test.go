package session

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	testClaudeSession = "550e8400-e29b-41d4-a716-446655440000"
	testCompactPrompt = "CRITICAL: Respond with TEXT ONLY. Do NOT call any tools.\n\nSummarize."
)

// headerValues lists request headers by the name a client would write.
type headerValues map[string]string

// extractFixture resolves one request without gateway metadata.
func extractFixture(values headerValues, body string) SessionInfo {
	headers := http.Header{}
	for name, value := range values {
		headers.Set(name, value)
	}
	return ExtractSessionInfo(headers, []byte(body), nil)
}

// jsonFixture encodes a fixture value.
func jsonFixture(t testing.TB, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return string(raw)
}

// TestExtractSessionInfoNoSignals gives a request without identity or usable
// JSON. It has no session and no source, and never fails.
func TestExtractSessionInfoNoSignals(t *testing.T) {
	want := SessionInfo{ClientType: ClientTypeGeneric}
	require.Equal(t, want, ExtractSessionInfo(nil, nil, nil))
	for _, body := range []string{
		"", " ", "null", "[]", `"text"`, "{", `{"session_id"`, `{"metadata":`, `{"metadata":"x","labels":[1]}`,
		"\xff\xfe", `{"metadata":{"user_id":"{\"session_id\":"}}`, `{"messages":[]}`,
	} {
		require.Equal(t, want, extractFixture(nil, body), "%q", body)
	}
}

// TestExtractSessionInfoPriority starts from a request carrying every signal and
// removes the winner each time, so each level is checked against all below it.
func TestExtractSessionInfoPriority(t *testing.T) {
	headers := headerValues{
		"X-Request-Id":          "session-from-request-id",
		"X-Codex-Turn-Metadata": `{"session_id":"turn-session"}`,
		"X-Codex-Window-Id":     "window-thread:1",
	}
	metadata := map[string]any{
		"session_id": "claude-metadata",
		"user_id":    `{"device_id":"d","session_id":"` + testClaudeSession + `"}`,
	}
	body := map[string]any{
		"session_id":           "codex-body",
		"metadata":             metadata,
		"previous_response_id": "resp_123",
		"labels":               map[string]any{"cascade_id": "cascade"},
		"task_id":              "task",
		"conversation_id":      "conversation",
		"prompt_cache_key":     "cache",
		"instructions":         "You are helpful.",
		"input":                "first question",
	}
	steps := []struct {
		source   string // where the winner comes from
		remove   string // its header, or key of body or metadata
		explicit bool
	}{
		{"X-Session-Id", "", true},
		{"X-Session-Affinity", "", true},
		{"X-Opencode-Session", "", true},
		{"X-Slot-Session-Id", "", true},
		{"X-Request-Id", "", true},
		{"Session-Id", "", true},
		{"Session_id", "", true},
		{"x-codex-turn-metadata", "X-Codex-Turn-Metadata", true},
		{"session_id", "", true},
		{"Thread-Id", "", true},
		{"X-Codex-Window-Id", "", true},
		{"metadata.session_id", "session_id", true},
		{"metadata.user_id", "user_id", true},
		{"X-Claude-Code-Session-Id", "", true},
		{"X-Claude-Session-Id", "", true},
		{"X-Conversation-Id", "", true},
		{"Conversation_id", "", true},
		{"X-Grok-Conv-Id", "", true},
		{"previous_response_id", "", false},
		{"X-Goog-Session-Id", "", true},
		{"X-Http-Session-Id", "", true},
		{"labels.cascade_id", "labels", true},
		{"X-Roo-Task-Id", "", true},
		{"X-Cline-Task-Id", "", true},
		{"X-Task-Id", "", true},
		{"task_id", "", true},
		{"conversation_id", "", true},
		{"prompt_cache_key", "", false},
		{SourceInferred, "input", false},
		{SourceInferred, "instructions", false},
		{"", "", false},
	}
	for i, step := range steps {
		if step.source != "" && step.source[0] >= 'A' && step.source[0] <= 'Z' && headers[step.source] == "" {
			headers[step.source] = "header-" + strconv.Itoa(i)
		}
	}
	for i, step := range steps {
		info := extractFixture(headers, jsonFixture(t, body))
		require.Equal(t, step.source, info.Source, "step %d", i)
		require.Equal(t, step.explicit, info.IsExplicit, step.source)
		require.Equal(t, step.source == "", info.ClientSessionID == "", step.source)
		switch step.remove {
		case "input":
			require.Equal(t, InferredFromContent, info.Metadata[MetadataInferredFrom])
		case "instructions":
			require.Equal(t, InferredFromSystemPrompt, info.Metadata[MetadataInferredFrom])
		}

		remove := step.remove
		if remove == "" {
			remove = step.source
		}
		if strings.HasPrefix(step.source, "metadata.") {
			delete(metadata, remove)
			continue
		}
		delete(headers, remove)
		delete(body, remove)
	}
}

// TestExtractSessionInfoBodyFields reads the identifier from the field names and
// wrappers clients use.
func TestExtractSessionInfoBodyFields(t *testing.T) {
	for _, test := range []struct{ body, source string }{
		{`{"sessionId":"id-1"}`, "sessionId"},
		{`{"client_metadata":{"session_id":"id-1"}}`, "client_metadata.session_id"},
		{`{"extra_body":{"session_id":"id-1"}}`, "extra_body.session_id"},
		{`{"client_metadata":{"thread_id":"id-1"}}`, "client_metadata.thread_id"},
		{`{"request":{"session_id":"id-1","contents":[]}}`, "request.session_id"},
		{`{"request":{"labels":{"cascade_id":"id-1"}}}`, "request.labels.cascade_id"},
		{`{"type":"response.create","response":{"session_id":"id-1"}}`, "response.session_id"},
		{`{"metadata":{"taskId":"id-1"}}`, "metadata.taskId"},
		{`{"conversation":{"id":"id-1"}}`, "conversation.id"},
		{`{"conversation":"id-1"}`, "conversation"},
		{`{"chat_id":"id-1"}`, "chat_id"},
		{`{"metadata":{"conversation_id":"id-1"}}`, "metadata.conversation_id"},
	} {
		info := extractFixture(nil, test.body)
		require.Equal(t, "id-1", info.ClientSessionID, test.body)
		require.Equal(t, test.source, info.Source, test.body)
		require.True(t, info.IsExplicit, test.body)
	}
	require.Empty(t, extractFixture(nil, `{"response":{"session_id":"id-1"}}`).Source, "only a WebSocket frame wraps a request")
}

// TestExtractSessionInfoRejectsUnusableValues checks that a value which cannot
// identify a session lets the next signal win.
func TestExtractSessionInfoRejectsUnusableValues(t *testing.T) {
	for name, bad := range map[string]string{
		"control character": "bad\r\nX-Injected: 1",
		"overlong":          strings.Repeat("a", 10_000),
		"blank":             "   ",
	} {
		t.Run(name, func(t *testing.T) {
			info := ExtractSessionInfo(http.Header{"X-Session-Id": {bad}, "Session-Id": {" good "}}, nil, nil)
			require.Equal(t, "good", info.ClientSessionID)
			require.Equal(t, "Session-Id", info.Source)
		})
	}

	info := extractFixture(nil, `{"session_id":{"a":1},"sessionId":true,"chat_id":12345678901234567890}`)
	require.Equal(t, "12345678901234567890", info.ClientSessionID, "numbers keep every digit")
	require.Equal(t, "first", extractFixture(nil, `{"session_id":"first","session_id":"second"}`).ClientSessionID)

	// Gateways and SDKs assign a new X-Request-Id to every request.
	require.Empty(t, extractFixture(headerValues{"X-Request-Id": "req-7f3a"}, "").Source)
	// A message ID in this field is a client mistake.
	require.Empty(t, extractFixture(nil, `{"previous_response_id":"msg_1"}`).Source)
	// An account identifier is not a session.
	require.Empty(t, extractFixture(nil, `{"metadata":{"user_id":"plain-user"}}`).Source)
}

// TestExtractSessionInfoDoesNotRetainBody overwrites the body, which the gateway
// reuses, and expects the identifiers to stay intact.
func TestExtractSessionInfoDoesNotRetainBody(t *testing.T) {
	body := []byte(`{"session_id":"session-original","parent_session_id":"parent-original","metadata":{"task_id":"task-original"}}`)
	info := ExtractSessionInfo(nil, body, nil)
	copy(body, bytes.Repeat([]byte("x"), len(body)))
	require.Equal(t, "session-original", info.ClientSessionID)
	require.Equal(t, "parent-original", info.ParentSessionID)
	require.Equal(t, "task-original", info.Metadata[MetadataTaskID])
}

// TestExtractSessionInfoCallerScope accepts only an authenticated API key ID as
// the tenant; client input never sets it.
func TestExtractSessionInfoCallerScope(t *testing.T) {
	for id, want := range map[string]string{"42": "key:42", "": "", "0": "", "-1": "", "42|x": ""} {
		info := ExtractSessionInfo(nil, []byte(`{"api_key_id":"7"}`), map[string]string{MetaAPIKeyID: id})
		require.Equal(t, want, info.CallerScope, "%q", id)
	}
}

// TestExtractSessionInfoTaskSignals keeps Roo, Cline and Hermes signals when
// another field supplies the identifier, from headers and from the body.
func TestExtractSessionInfoTaskSignals(t *testing.T) {
	for name, test := range map[string]struct {
		headers headerValues
		body    string
		want    map[string]string
		parent  string
	}{
		"roo headers": {
			headerValues{"X-Roo-Task-Id": "task", "X-Roo-Action-Id": "action"},
			"",
			map[string]string{MetadataTaskID: "task", MetadataActionID: "action"},
			"",
		},
		"roo body": {
			nil, `{"metadata":{"task_id":"task","action_id":"action"}}`,
			map[string]string{MetadataTaskID: "task", MetadataActionID: "action"},
			"",
		},
		"cline header": {headerValues{"X-Cline-Task-Id": "task"}, "", map[string]string{MetadataTaskID: "task"}, ""},
		"cline body":   {nil, `{"taskId":"task"}`, map[string]string{MetadataTaskID: "task"}, ""},
		"hermes header": {
			headerValues{"X-Hermes-Parent-Subagent-Id": "planner"},
			"",
			map[string]string{MetadataParentSubagentID: "planner"},
			"planner",
		},
		"hermes body": {
			nil, `{"extra_body":{"parent_subagent_id":"planner"}}`,
			map[string]string{MetadataParentSubagentID: "planner"},
			"planner",
		},
		"hermes with explicit parent": {
			headerValues{"X-Hermes-Parent-Subagent-Id": "planner", "X-Parent-Session-Id": "parent"},
			"",
			map[string]string{MetadataParentSubagentID: "planner"},
			"parent",
		},
		"parent task": {nil, `{"parent_task_id":"outer"}`, nil, "outer"},
		"header first": {
			headerValues{"X-Roo-Task-Id": "header"},
			`{"task_id":"body"}`,
			map[string]string{MetadataTaskID: "header"},
			"",
		},
	} {
		t.Run(name, func(t *testing.T) {
			headers := headerValues{"X-Session-Id": "session"}
			maps.Copy(headers, test.headers)
			info := extractFixture(headers, test.body)
			require.Equal(t, "session", info.ClientSessionID)
			require.Equal(t, test.want, info.Metadata)
			require.Equal(t, test.parent, info.ParentSessionID)
		})
	}
}

// TestExtractSessionInfoClaudeIdentity reads both encodings of metadata.user_id
// and the agent headers, which share the session of the main agent.
func TestExtractSessionInfoClaudeIdentity(t *testing.T) {
	userID := func(value string) string {
		return jsonFixture(t, map[string]any{"metadata": map[string]string{"user_id": value}})
	}
	for name, value := range map[string]string{
		"json":   `{"device_id":"d","account_uuid":"","session_id":"` + testClaudeSession + `"}`,
		"legacy": "user_" + strings.Repeat("a", 64) + "_account__session_" + testClaudeSession,
	} {
		t.Run(name, func(t *testing.T) {
			info := extractFixture(nil, userID(value))
			require.Equal(t, testClaudeSession, info.ClientSessionID)
			require.Equal(t, "metadata.user_id", info.Source)
			require.Equal(t, ClientTypeClaudeCode, info.ClientType)
		})
	}

	main := extractFixture(headerValues{"X-Claude-Code-Session-Id": "s", "X-Claude-Code-Agent-Id": "main"}, "")
	require.Equal(t, TopLevel, main.Level())
	require.Empty(t, main.AgentID)

	agent := extractFixture(headerValues{
		"X-Claude-Code-Session-Id": "s", "X-Claude-Code-Agent-Id": "reviewer", "X-Claude-Code-Parent-Agent-Id": "planner",
	}, "")
	require.Equal(t, Agent, agent.Level())
	require.Equal(t, "reviewer", agent.AgentID)
	require.Equal(t, "s", agent.ParentSessionID)
	require.Equal(t, "s", agent.RootSessionID)
	require.Equal(t, "planner", agent.Metadata[MetadataParentAgentID])
}

// TestExtractSessionInfoCodexHierarchy covers the thread signals of Codex over
// HTTP headers and WebSocket frames.
func TestExtractSessionInfoCodexHierarchy(t *testing.T) {
	t.Run("main thread", func(t *testing.T) {
		info := extractFixture(headerValues{"Session-Id": "s", "Thread-Id": "s"}, "")
		require.Equal(t, TopLevel, info.Level())
		require.Empty(t, info.ParentSessionID)
	})
	t.Run("subagent shares the session", func(t *testing.T) {
		info := extractFixture(headerValues{
			"Session-Id": "s", "Thread-Id": "child", "X-Openai-Subagent": "collab_spawn",
			"X-Codex-Parent-Thread-Id": "middle",
			"X-Codex-Turn-Metadata":    `{"agent_name":"/root/reviewer","request_kind":"turn"}`,
		}, "")
		require.Equal(t, "s", info.ClientSessionID)
		require.Equal(t, "middle", info.ParentSessionID)
		require.Equal(t, "s", info.RootSessionID)
		require.Equal(t, "reviewer", info.AgentID)
		require.Equal(t, Agent, info.Level())
		require.Equal(t, map[string]string{
			MetadataThreadID: "child", MetadataSubagentKind: "collab_spawn", MetadataRequestKind: "turn",
		}, info.Metadata)
	})
	t.Run("thread from window", func(t *testing.T) {
		info := extractFixture(headerValues{"Session-Id": "s", "X-Codex-Window-Id": "child:3"}, "")
		require.Equal(t, "child", info.Metadata[MetadataThreadID])
		require.Equal(t, "child", info.AgentID)
		require.Equal(t, "s", info.ParentSessionID)
	})
	t.Run("frame metadata", func(t *testing.T) {
		info := extractFixture(nil, `{"type":"response.create","response":{"client_metadata":{"session_id":"s",`+
			`"x-codex-turn-metadata":"{\"thread_id\":\"child\",\"parent_thread_id\":\"p\",\"subagent_kind\":\"guardian\"}"}}}`)
		require.Equal(t, "s", info.ClientSessionID)
		require.Equal(t, "p", info.ParentSessionID)
		require.Equal(t, "guardian", info.Metadata[MetadataSubagentKind])
		require.Equal(t, ClientTypeCodex, info.ClientType)
	})
	t.Run("fork", func(t *testing.T) {
		info := extractFixture(headerValues{
			"Session-Id": "s", "Thread-Id": "s", "X-Codex-Turn-Metadata": `{"forked_from_thread_id":"origin"}`,
		}, "")
		require.Equal(t, Fork, info.Level())
		require.Equal(t, "origin", info.ForkID)
		require.Equal(t, "origin", info.ParentSessionID)
		require.Empty(t, info.AgentID)
	})
	t.Run("disabled subagent header", func(t *testing.T) {
		require.Equal(t, TopLevel, extractFixture(headerValues{"Session-Id": "s", "X-Openai-Subagent": "false"}, "").Level())
	})
}

// TestExtractSessionInfoDeclaredHierarchy reads parents, roots and forks other
// clients declare, and ignores a session that names itself as its parent.
func TestExtractSessionInfoDeclaredHierarchy(t *testing.T) {
	info := extractFixture(headerValues{"X-Session-Id": "child", "X-Parent-Session-Id": "parent"}, `{"parent_id":"body"}`)
	require.Equal(t, "parent", info.ParentSessionID)
	require.Equal(t, Agent, info.Level())

	info = extractFixture(nil, `{"session_id":"child","metadata":{"parentSessionId":"parent","root_session_id":"root","agent_name":"helper"}}`)
	require.Equal(t, []string{"parent", "root", "helper"}, []string{info.ParentSessionID, info.RootSessionID, info.AgentID})

	info = extractFixture(nil, `{"request":{"labels":{"cascade_id":"c","parent_cascade_id":"p","root_cascade_id":"r"}}}`)
	require.Equal(t, []string{"p", "r"}, []string{info.ParentSessionID, info.RootSessionID})
	require.Equal(t, ClientTypeAntigravity, info.ClientType)

	info = extractFixture(nil, `{"session_id":"child","forkSource":{"sessionId":"origin"}}`)
	require.Equal(t, Fork, info.Level())
	require.Equal(t, "origin", info.ForkID)

	info = extractFixture(nil, `{"session_id":"child","parent_session_id":"origin","is_fork":true}`)
	require.Equal(t, "origin", info.ForkID)

	info = extractFixture(nil, `{"session_id":"same","parent_session_id":"same","forked_from_id":"same"}`)
	require.Equal(t, TopLevel, info.Level())
	require.Empty(t, info.ParentSessionID)
}

// TestExtractSessionInfoCompaction recognizes every marker of a history summary.
// The request stays with the session it summarizes.
func TestExtractSessionInfoCompaction(t *testing.T) {
	codex := func(metadata string) headerValues {
		return headerValues{"Session-Id": "s", "X-Codex-Turn-Metadata": metadata}
	}
	for name, info := range map[string]SessionInfo{
		"request kind":  extractFixture(codex(`{"request_kind":"compaction","turn_id":"turn-9"}`), ""),
		"subagent kind": extractFixture(headerValues{"Session-Id": "s", "X-Openai-Subagent": "compact"}, ""),
		"trigger item":  extractFixture(codex(`{}`), `{"input":[{"type":"message"},{"type":"compaction_trigger"}]}`),
		"body flag":     extractFixture(codex(`{}`), `{"metadata":{"is_compaction":true}}`),
		"claude prompt": extractFixture(headerValues{"X-Claude-Code-Session-Id": "s"}, jsonFixture(t, map[string]any{
			"messages": []any{map[string]any{"role": "user", "content": testCompactPrompt}},
		})),
		"endpoint": ExtractSessionInfo(http.Header{"Session-Id": {"s"}}, nil, map[string]string{MetaRequestPath: "/v1/responses/compact"}),
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, Compaction, info.Level())
			require.Equal(t, "s", info.ClientSessionID)
			require.Equal(t, name == "request kind", info.CompactionID == "turn-9")
		})
	}

	mention := extractFixture(nil, `{"input":[{"role":"user","content":"what is compaction_trigger?"}]}`)
	require.Equal(t, TopLevel, mention.Level())
}

// TestExtractSessionInfoInferredIdentity derives a stable identifier from the
// opening of a conversation. A shared system prompt never links two of them.
func TestExtractSessionInfoInferredIdentity(t *testing.T) {
	const system = `"system":"You are a coding agent."`
	first := extractFixture(nil, `{`+system+`,"messages":[{"role":"user","content":"Fix the parser"}]}`)
	require.Equal(t, SourceInferred, first.Source)
	require.False(t, first.IsExplicit)
	require.NotContains(t, first.ClientSessionID, "parser", "the prompt itself is not exposed")

	for name, body := range map[string]string{
		"later turn":     `{` + system + `,"messages":[{"role":"user","content":"Fix the parser"},{"role":"assistant","content":"Done"},{"role":"user","content":"Thanks"}]}`,
		"cache marker":   `{` + system + `,"messages":[{"role":"user","content":[{"type":"text","text":"Fix the parser","cache_control":{"type":"ephemeral"}}]}]}`,
		"system message": `{"messages":[{"role":"system","content":"You are a coding agent."},{"role":"user","content":"Fix the parser"}]}`,
		"responses":      `{"instructions":"You are a coding agent.","input":[{"role":"user","content":[{"type":"input_text","text":"Fix the parser"}]}]}`,
		"gemini":         `{"systemInstruction":{"parts":[{"text":"You are a coding agent."}]},"contents":[{"role":"user","parts":[{"text":"Fix the parser"}]}]}`,
	} {
		require.Equal(t, first.ClientSessionID, extractFixture(nil, body).ClientSessionID, name)
	}

	other := extractFixture(nil, `{`+system+`,"messages":[{"role":"user","content":"Write the docs"}]}`)
	require.NotEqual(t, first.ClientSessionID, other.ClientSessionID)
	onlySystem := extractFixture(nil, `{`+system+`,"messages":[]}`)
	require.Equal(t, InferredFromSystemPrompt, onlySystem.Metadata[MetadataInferredFrom])
	require.NotEqual(t, first.ClientSessionID, onlySystem.ClientSessionID)
}

// TestExtractSessionInfoClientType identifies clients by name first and by a
// signal of their own otherwise.
func TestExtractSessionInfoClientType(t *testing.T) {
	for name, test := range map[string]struct {
		headers headerValues
		want    string
	}{
		"claude agent":            {headerValues{"User-Agent": "claude-cli/2.1.78 (external, cli)"}, ClientTypeClaudeCode},
		"codex agent":             {headerValues{"User-Agent": "codex-tui/0.120.0 (Linux; x86_64)"}, ClientTypeCodex},
		"codex originator":        {headerValues{"Originator": "codex_cli_rs"}, ClientTypeCodex},
		"claude header":           {headerValues{"X-Claude-Code-Session-Id": "s"}, ClientTypeClaudeCode},
		"codex header":            {headerValues{"X-Codex-Window-Id": "w:1"}, ClientTypeCodex},
		"opencode header":         {headerValues{"X-Opencode-Session": "s"}, ClientTypeOpenCode},
		"antigravity header":      {headerValues{"X-Http-Session-Id": "s"}, ClientTypeAntigravity},
		"roo title":               {headerValues{"X-Title": "Roo Code", "User-Agent": "OpenAI/JS 5.0"}, ClientTypeRoo},
		"cline header":            {headerValues{"X-Cline-Task-Id": "t"}, ClientTypeCline},
		"hermes header":           {headerValues{"X-Hermes-Parent-Subagent-Id": "p"}, ClientTypeHermes},
		"name beats signal":       {headerValues{"User-Agent": "opencode/1.2.3", "X-Codex-Turn-Metadata": `{}`}, ClientTypeOpenCode},
		"bare session identifies": {headerValues{"Session-Id": "s", "User-Agent": "OpenAI/Python 2.0"}, ClientTypeGeneric},
	} {
		require.Equal(t, test.want, extractFixture(test.headers, "").ClientType, name)
	}
}

// BenchmarkExtractSessionInfoLargeBody measures a long conversation without any
// session field, the case that inspects the most of the body.
func BenchmarkExtractSessionInfoLargeBody(b *testing.B) {
	turn := `{"role":"assistant","content":"` + strings.Repeat("x", 1000) + `"},`
	body := []byte(`{"messages":[{"role":"user","content":"start"},` + strings.Repeat(turn, 4000) + `{"role":"user","content":"go"}],"model":"m"}`)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		benchmarkStringSink = ExtractSessionInfo(nil, body, nil).ClientSessionID
	}
}
