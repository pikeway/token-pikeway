package session

import (
	"maps"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// clientFixture describes how one client identifies its conversations.
type clientFixture struct {
	clientType string
	source     string // expected Source outside a WebSocket frame
	session    string // empty when the client sends no identifier
	headers    headerValues
	fields     map[string]any // body fields beside the history
	gemini     bool           // uses contents instead of messages or input
	responses  bool

	// A child is a request of an agent the conversation spawned.
	childHeaders headerValues
	childFields  map[string]any
	childSession string // identifier of the child
	childParent  string
	childAgent   string
	childRoot    string

	forkHeaders headerValues // signals of a branch from "origin"
	forkFields  map[string]any

	compactHeaders headerValues
	compactFields  map[string]any
	compactPrompt  string // last user message when the prompt is the marker
}

// clientFixtures covers every client type SessionInfo reports.
func clientFixtures() []clientFixture {
	compactFlag := map[string]any{"metadata": map[string]any{"is_compaction": true}}
	forkField := map[string]any{"forked_from_id": "origin"}
	claudeUser := map[string]any{"metadata": map[string]any{
		"user_id": `{"device_id":"d","account_uuid":"","session_id":"` + testClaudeSession + `"}`,
	}}
	return []clientFixture{
		{
			clientType: ClientTypeClaudeCode, source: "metadata.user_id", session: testClaudeSession,
			headers: headerValues{"User-Agent": "claude-cli/2.1.78 (external, cli)", "X-Claude-Code-Session-Id": testClaudeSession},
			fields:  claudeUser,
			childHeaders: headerValues{
				"X-Claude-Code-Agent-Id": "reviewer", "X-Claude-Code-Parent-Agent-Id": "planner",
			},
			childSession: testClaudeSession, childParent: testClaudeSession, childAgent: "reviewer", childRoot: testClaudeSession,
			forkFields: forkField, compactPrompt: testCompactPrompt,
		},
		{
			clientType: ClientTypeCodex, source: "Session-Id", session: "codex-session", responses: true,
			headers: headerValues{
				"User-Agent": "codex_cli_rs/0.120.0 (Linux; x86_64)", "Session-Id": "codex-session", "Thread-Id": "codex-session",
			},
			childHeaders: headerValues{
				"Thread-Id": "child-thread", "X-Codex-Parent-Thread-Id": "codex-session", "X-Openai-Subagent": "collab_spawn",
			},
			childSession: "codex-session", childParent: "codex-session", childAgent: "child-thread", childRoot: "codex-session",
			forkHeaders:    headerValues{"X-Codex-Turn-Metadata": `{"forked_from_thread_id":"origin"}`},
			compactHeaders: headerValues{"X-Codex-Turn-Metadata": `{"request_kind":"compaction","turn_id":"turn-1"}`},
		},
		{
			clientType: ClientTypeGeminiCLI, source: "X-Goog-Session-Id", session: "gemini-session", gemini: true,
			headers:      headerValues{"User-Agent": "GeminiCLI/0.9.0/gemini-3-pro (linux; x64)", "X-Goog-Session-Id": "gemini-session"},
			childHeaders: headerValues{"X-Goog-Session-Id": "gemini-child"}, childFields: map[string]any{"parentSessionId": "gemini-session"},
			childSession: "gemini-child", childParent: "gemini-session",
			forkFields: forkField, compactFields: compactFlag,
		},
		{
			clientType: ClientTypeOpenCode, source: "X-Session-Affinity", session: "ses_open", responses: true,
			headers:      headerValues{"User-Agent": "opencode/1.2.3", "X-Session-Affinity": "ses_open"},
			childHeaders: headerValues{"X-Session-Affinity": "ses_child", "X-Parent-Session-Affinity": "ses_open"},
			childSession: "ses_child", childParent: "ses_open",
			forkFields: forkField, compactFields: compactFlag,
		},
		{
			clientType: ClientTypeAntigravity, source: "labels.cascade_id", session: "cascade", gemini: true,
			headers: headerValues{"User-Agent": "antigravity/1.15.8 linux/amd64"},
			fields:  map[string]any{"labels": map[string]any{"cascade_id": "cascade"}},
			childFields: map[string]any{"labels": map[string]any{
				"cascade_id": "cascade-child", "parent_cascade_id": "cascade", "root_cascade_id": "cascade",
			}},
			childSession: "cascade-child", childParent: "cascade", childRoot: "cascade",
			forkFields: forkField, compactFields: compactFlag,
		},
		{
			clientType: ClientTypeDSH, source: "X-Session-Id", session: "dsh-session",
			headers:      headerValues{"User-Agent": "deepseek-harness/0.3.0 dsh-profile/headless", "X-Session-Id": "dsh-session"},
			childHeaders: headerValues{"X-Session-Id": "dsh-child", "X-Parent-Session-Id": "dsh-session", "X-Agent-Id": "scout"},
			childSession: "dsh-child", childParent: "dsh-session", childAgent: "scout",
			forkFields: forkField, compactFields: compactFlag,
		},
		{
			clientType: ClientTypeRoo, source: "X-Roo-Task-Id", session: "roo-task",
			headers:      headerValues{"User-Agent": "RooCode/3.30.0", "X-Roo-Task-Id": "roo-task", "X-Roo-Action-Id": "action"},
			childHeaders: headerValues{"X-Roo-Task-Id": "roo-child", "X-Parent-Task-Id": "roo-task"},
			childSession: "roo-child", childParent: "roo-task",
			forkFields: forkField, compactFields: compactFlag,
		},
		{
			clientType: ClientTypeCline, source: "X-Cline-Task-Id", session: "cline-task",
			headers:      headerValues{"X-Title": "Cline", "User-Agent": "OpenAI/JS 5.0", "X-Cline-Task-Id": "cline-task"},
			childHeaders: headerValues{"X-Cline-Task-Id": "cline-child"}, childFields: map[string]any{"parent_task_id": "cline-task"},
			childSession: "cline-child", childParent: "cline-task",
			forkFields: forkField, compactFields: compactFlag,
		},
		{
			clientType: ClientTypeHermes, source: "session_id", session: "hermes-session",
			headers: headerValues{"X-Title": "Hermes Agent"}, fields: map[string]any{"session_id": "hermes-session"},
			childHeaders: headerValues{"X-Hermes-Parent-Subagent-Id": "planner"}, childFields: map[string]any{"session_id": "hermes-child"},
			childSession: "hermes-child", childParent: "planner",
			forkFields: forkField, compactFields: compactFlag,
		},
		{
			clientType: ClientTypeCursor, source: "metadata.conversation_id", session: "composer",
			headers: headerValues{"User-Agent": "Cursor/2.3.0"}, fields: map[string]any{"metadata": map[string]any{"conversation_id": "composer"}},
			childFields:  map[string]any{"metadata": map[string]any{"conversation_id": "composer-child", "parent_conversation_id": "composer"}},
			childSession: "composer-child", childParent: "composer",
			forkFields: forkField, compactHeaders: headerValues{"X-Openai-Subagent": "compact"},
		},
		{
			clientType: ClientTypeGeneric, source: SourceInferred,
			headers:      headerValues{"User-Agent": "OpenAI/Python 2.0"},
			childHeaders: headerValues{"X-Session-Id": "generic-child", "X-Parent-Session-Id": "generic"},
			childSession: "generic-child", childParent: "generic",
			forkFields: forkField, compactFields: compactFlag,
		},
	}
}

// body encodes a request whose history is the opening message followed by later
// items in the client's protocol.
func (f clientFixture) body(t *testing.T, extra map[string]any, later ...any) map[string]any {
	t.Helper()
	body := map[string]any{"model": "model"}
	maps.Copy(body, f.fields)
	maps.Copy(body, extra)
	history := append([]any{f.message("user", "Fix the parser")}, later...)
	switch {
	case f.gemini:
		body["systemInstruction"] = map[string]any{"parts": []any{map[string]any{"text": "You are an agent."}}}
		body["contents"] = history
	case f.responses:
		body["instructions"], body["input"] = "You are an agent.", history
	default:
		body["system"], body["messages"] = "You are an agent.", history
	}
	return body
}

func (f clientFixture) message(role, text string) map[string]any {
	if f.gemini {
		return map[string]any{"role": role, "parts": []any{map[string]any{"text": text}}}
	}
	return map[string]any{"role": role, "content": text}
}

// parallelTools returns two tool calls of one turn and their results.
func (f clientFixture) parallelTools() []any {
	switch {
	case f.gemini:
		call := func(name string) any { return map[string]any{"functionCall": map[string]any{"name": name}} }
		result := func(name string) any { return map[string]any{"functionResponse": map[string]any{"name": name}} }
		return []any{
			map[string]any{"role": "model", "parts": []any{call("read"), call("grep")}},
			map[string]any{"role": "user", "parts": []any{result("read"), result("grep")}},
		}
	case f.responses:
		return []any{
			map[string]any{"type": "function_call", "call_id": "a", "name": "read", "arguments": "{}"},
			map[string]any{"type": "function_call", "call_id": "b", "name": "grep", "arguments": "{}"},
			map[string]any{"type": "function_call_output", "call_id": "a", "output": "one"},
			map[string]any{"type": "function_call_output", "call_id": "b", "output": "two"},
		}
	default:
		call := func(id string) any { return map[string]any{"type": "tool_use", "id": id, "name": "read"} }
		result := func(id string) any {
			return map[string]any{"type": "tool_result", "tool_use_id": id, "content": "one"}
		}
		return []any{
			map[string]any{"role": "assistant", "content": []any{call("a"), call("b")}},
			map[string]any{"role": "user", "content": []any{result("a"), result("b")}},
		}
	}
}

// resolve extracts the session of a request with the client's own headers,
// overridden by extra.
func (f clientFixture) resolve(t *testing.T, extra headerValues, body map[string]any) SessionInfo {
	t.Helper()
	headers := http.Header{}
	for _, values := range []headerValues{f.headers, extra} {
		for name, value := range values {
			headers.Set(name, value)
		}
	}
	return ExtractSessionInfo(headers, []byte(jsonFixture(t, body)), map[string]string{MetaAPIKeyID: "7"})
}

// TestSessionInfoClientScenarios drives every client through the shapes one
// conversation takes. Turns, tools, transports and retries keep its identity;
// agents, forks and compactions are told apart from it.
func TestSessionInfoClientScenarios(t *testing.T) {
	for _, client := range clientFixtures() {
		t.Run(client.clientType, func(t *testing.T) {
			single := client.resolve(t, nil, client.body(t, nil))
			require.Equal(t, client.clientType, single.ClientType)
			require.Equal(t, client.source, single.Source)
			require.Equal(t, TopLevel, single.Level())
			require.Equal(t, client.session != "", single.IsExplicit)
			require.NotEmpty(t, single.ClientSessionID)
			if client.session != "" {
				require.Equal(t, client.session, single.ClientSessionID)
			}

			multi := []any{client.message("assistant", "Done"), client.message("user", "Now the tests")}
			for name, body := range map[string]map[string]any{
				"multi turn":     client.body(t, nil, multi...),
				"parallel tools": client.body(t, nil, client.parallelTools()...),
				"sse":            client.body(t, map[string]any{"stream": true}),
				"retry":          client.body(t, nil),
			} {
				t.Run(name, func(t *testing.T) {
					require.Equal(t, single, client.resolve(t, nil, body))
				})
			}

			t.Run("websocket", func(t *testing.T) {
				flat := client.body(t, map[string]any{"type": "response.create"})
				require.Equal(t, single, client.resolve(t, nil, flat))

				info := client.resolve(t, nil, map[string]any{"type": "response.create", "response": client.body(t, nil)})
				require.Equal(t, single.ClientSessionID, info.ClientSessionID)
				require.Equal(t, single.IsExplicit, info.IsExplicit)
				require.Equal(t, single.Level(), info.Level())
			})

			t.Run("agent", func(t *testing.T) {
				info := client.resolve(t, client.childHeaders, client.body(t, client.childFields))
				require.Equal(t, Agent, info.Level())
				require.Equal(t, client.childSession, info.ClientSessionID)
				require.Equal(t, client.childParent, info.ParentSessionID)
				require.Equal(t, client.childAgent, info.AgentID)
				require.Equal(t, client.childRoot, info.RootSessionID)

				// Whatever the client shares, stored state never is.
				state, ok := info.ForPurpose(StateAccess)
				require.True(t, ok)
				parentState, _ := single.ForPurpose(StateAccess)
				require.NotEqual(t, parentState, state)
			})

			t.Run("fork", func(t *testing.T) {
				info := client.resolve(t, client.forkHeaders, client.body(t, client.forkFields, multi...))
				require.Equal(t, Fork, info.Level())
				require.Equal(t, "origin", info.ForkID)
				require.Equal(t, "origin", info.ParentSessionID)
			})

			t.Run("compaction", func(t *testing.T) {
				history := multi
				if client.compactPrompt != "" {
					history = append(history, client.message("assistant", "Done"), client.message("user", client.compactPrompt))
				}
				info := client.resolve(t, client.compactHeaders, client.body(t, client.compactMetadata(), history...))
				require.Equal(t, Compaction, info.Level())
				require.Equal(t, single.ClientSessionID, info.ClientSessionID)
			})
		})
	}
}

// compactMetadata adds the compaction flag beside metadata the client always
// sends.
func (f clientFixture) compactMetadata() map[string]any {
	fields := maps.Clone(f.compactFields)
	flag, _ := fields["metadata"].(map[string]any)
	own, _ := f.fields["metadata"].(map[string]any)
	if flag != nil && own != nil {
		merged := maps.Clone(own)
		maps.Copy(merged, flag)
		fields["metadata"] = merged
	}
	return fields
}
