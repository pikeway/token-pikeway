package harness_regression

import (
	"log/slog"
	"maps"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway/session"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// harness_session_scenario_test.go covers gateway/session/{info,extract,identity,log}.go
// (capabilities 1 to 5, bug 8) with the requests real clients send.

const (
	claudeSession = "c72554f2-1234-5678-abcd-123456789abc"
	codexSession  = "0199a213-81c0-7800-8aa1-bbab2a035a53"

	// compactPrompt opens the summary request of Claude Code, which carries no
	// marker field.
	compactPrompt = "CRITICAL: Respond with TEXT ONLY. Do NOT call any tools.\n\nSummarize the conversation."
)

var (
	// sessionClients covers every client type SessionInfo reports.
	sessionClients = []sessionClient{
		{
			clientType: session.ClientTypeClaudeCode, protocol: messagesProtocol,
			signal: signal{
				headers: map[string]string{"User-Agent": "claude-cli/2.1.92 (external, cli)", "X-Claude-Code-Session-Id": claudeSession},
				body:    members{"metadata": members{"user_id": `{"device_id":"d","account_uuid":"","session_id":"` + claudeSession + `"}`}},
			},
			source: "metadata.user_id", session: claudeSession,
			fork: signal{headers: map[string]string{"X-Session-Id": "branch"}, body: members{"forked_from_id": claudeSession}}, prompt: compactPrompt,
		},
		{
			clientType: session.ClientTypeCodex, protocol: responsesProtocol,
			signal: signal{headers: map[string]string{
				"User-Agent": "codex_cli_rs/0.144.2 (Ubuntu 24.4.0; x86_64) xterm-256color", "Session-Id": codexSession, "Thread-Id": codexSession,
			}},
			source: "Session-Id", session: codexSession,
			fork: signal{headers: map[string]string{
				"Session-Id": "branch", "Thread-Id": "branch", "X-Codex-Turn-Metadata": `{"thread_id":"branch","forked_from_thread_id":"` + codexSession + `"}`,
			}},
			compaction: signal{headers: map[string]string{"X-Codex-Turn-Metadata": `{"request_kind":"compaction","turn_id":"turn_9"}`}},
		},
		{
			clientType: session.ClientTypeGeminiCLI, protocol: geminiProtocol,
			signal: signal{headers: map[string]string{"User-Agent": "GeminiCLI/0.45.1/gemini-3-pro (linux; x64)", "X-Goog-Session-Id": "gemini-1"}},
			source: "X-Goog-Session-Id", session: "gemini-1",
			fork:       signal{headers: map[string]string{"X-Goog-Session-Id": "branch"}, body: members{"previousSessionId": "gemini-1"}},
			compaction: compactionFlag,
		},
		{
			clientType: session.ClientTypeOpenCode, protocol: chatProtocol,
			signal: signal{headers: map[string]string{"User-Agent": "opencode/1.1.23 ai-sdk/5.0", "X-Session-Affinity": "ses_1"}},
			source: "X-Session-Affinity", session: "ses_1",
			fork: signal{headers: map[string]string{"X-Session-Affinity": "branch"}, body: members{"forked_from_id": "ses_1"}}, compaction: compactionFlag,
		},
		{
			clientType: session.ClientTypeAntigravity, protocol: geminiProtocol,
			signal: signal{headers: map[string]string{"User-Agent": "antigravity/1.15.8 linux/amd64"}, body: members{"labels": members{"cascade_id": "cascade-1"}}},
			source: "labels.cascade_id", session: "cascade-1",
			fork: signal{body: members{"labels": members{"cascade_id": "branch"}, "forked_from_id": "cascade-1"}}, compaction: compactionFlag,
		},
		{
			clientType: session.ClientTypeDSH, protocol: messagesProtocol,
			signal: signal{headers: map[string]string{"User-Agent": "deepseek-harness/0.9.2", "X-Session-Id": "dsh-1"}},
			source: "X-Session-Id", session: "dsh-1",
			fork: signal{headers: map[string]string{"X-Session-Id": "branch", "X-Parent-Session-Id": "dsh-1"}, body: members{"is_fork": true}}, compaction: compactionFlag,
		},
		{
			clientType: session.ClientTypeRoo, protocol: messagesProtocol,
			signal: signal{headers: map[string]string{"User-Agent": "RooCode/3.30.0", "X-Roo-Task-Id": "roo-1", "X-Roo-Action-Id": "action-1"}},
			source: "X-Roo-Task-Id", session: "roo-1",
			fork: signal{headers: map[string]string{"X-Roo-Task-Id": "branch"}, body: members{"forked_from_id": "roo-1"}}, compaction: compactionFlag,
		},
		{
			clientType: session.ClientTypeCline, protocol: chatProtocol,
			signal: signal{headers: map[string]string{"User-Agent": "OpenAI/JS 5.0", "X-Title": "Cline", "X-Cline-Task-Id": "cline-1"}},
			source: "X-Cline-Task-Id", session: "cline-1",
			fork: signal{headers: map[string]string{"X-Cline-Task-Id": "branch"}, body: members{"forked_from_id": "cline-1"}}, compaction: compactionFlag,
		},
		{
			clientType: session.ClientTypeHermes, protocol: chatProtocol,
			signal: signal{headers: map[string]string{"User-Agent": "OpenAI/Python 2.0", "X-Title": "Hermes Agent"}, body: members{"session_id": "hermes-1"}},
			source: "session_id", session: "hermes-1",
			fork: signal{body: members{"session_id": "branch", "forked_from_id": "hermes-1"}}, compaction: compactionFlag,
		},
		{
			clientType: session.ClientTypeCursor, protocol: chatProtocol,
			signal: signal{headers: map[string]string{"User-Agent": "Cursor/2.3.41"}, body: members{"conversation_id": "composer-1"}},
			source: "conversation_id", session: "composer-1",
			fork: signal{body: members{"conversation_id": "branch", "forked_from_id": "composer-1"}}, compaction: compactionFlag,
		},
		{
			clientType: session.ClientTypeGeneric, protocol: responsesProtocol,
			signal: signal{headers: map[string]string{"User-Agent": "python-requests/2.32"}},
			source: session.SourceInferred,
			fork:   signal{headers: map[string]string{"X-Session-Id": "branch"}, body: members{"forked_from_id": "origin"}}, compaction: compactionFlag,
		},
	}

	compactionFlag = signal{body: members{"metadata": members{"is_compaction": true}}}
)

type (
	// members are JSON fields of a request body.
	members = map[string]any

	// signal is what a client adds to its ordinary request: headers and body
	// members.
	signal struct {
		headers map[string]string
		body    members
	}

	// sessionClient describes how one client identifies its conversations.
	sessionClient struct {
		clientType string
		protocol   protocol.ProtocolID
		signal            // sent with every request of the conversation
		source     string // field the identifier is read from
		session    string // declared identifier, empty for a client without one
		fork       signal // branch of this conversation, whose own identifier is "branch"
		compaction signal
		prompt     string // last user message of a compaction, when it is the marker
	}
)

// resolveSession extracts the session of a request made of parts, later parts
// replacing the members of earlier ones.
func resolveSession(t *testing.T, parts ...signal) session.SessionInfo {
	t.Helper()
	headers, body := http.Header{}, members{}
	for _, part := range parts {
		for name, value := range part.headers {
			headers.Set(name, value)
		}
		maps.Copy(body, part.body)
	}
	return session.ExtractSessionInfo(headers, mustJSON(t, body), map[string]string{session.MetaAPIKeyID: "7"})
}

// history builds a conversation of alternating user and assistant messages.
func (c sessionClient) history(texts ...string) signal {
	var turns []any
	for i, text := range texts {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		if c.protocol == geminiProtocol {
			if role == "assistant" {
				role = "model"
			}
			turns = append(turns, members{"role": role, "parts": []any{members{"text": text}}})
			continue
		}
		turns = append(turns, members{"role": role, "content": text})
	}
	switch c.protocol {
	case geminiProtocol:
		return signal{body: members{"contents": turns}}
	case responsesProtocol:
		return signal{body: members{"model": "m", "input": turns}}
	default:
		return signal{body: members{"model": "m", "max_tokens": 1024, "messages": turns}}
	}
}

// parallelTools is a finished round of two tool calls in the client's protocol.
func (c sessionClient) parallelTools(t *testing.T) signal {
	t.Helper()
	body := parallelLoop(c.protocol)
	if c.protocol == geminiProtocol {
		body = []byte(`{"contents":[{"role":"user","parts":[{"text":"read both"}]},
			{"role":"model","parts":[{"functionCall":{"id":"call_a","name":"Read","args":{"file_path":"/work/a.txt"}}},{"functionCall":{"id":"call_b","name":"Read","args":{"file_path":"/work/b.txt"}}}]},
			{"role":"user","parts":[{"functionResponse":{"id":"call_a","name":"Read","response":{"output":"alpha"}}},{"functionResponse":{"id":"call_b","name":"Read","response":{"output":"bravo"}}}]}]}`)
	}
	fields, ok := gjson.ParseBytes(body).Value().(map[string]any)
	require.True(t, ok)
	return signal{body: fields}
}

// TestSessionInfo_UnifiedExtraction removes the strongest identity signal of a
// request one at a time. The next source in the documented order must take over
// until nothing identifies the request.
func TestSessionInfo_UnifiedExtraction(t *testing.T) {
	levels := []struct {
		name     string
		sent     signal
		source   string
		want     string // empty for digests, which are compared by prefix
		explicit bool
	}{
		{"1 generic session header", signal{headers: map[string]string{"X-Session-Id": "generic"}}, "X-Session-Id", "generic", true},
		{"2 request ID naming a session", signal{headers: map[string]string{"X-Request-Id": "session-42"}}, "X-Request-Id", "session-42", true},
		{"3 Codex session_id", signal{body: members{"session_id": codexSession}}, "session_id", codexSession, true},
		{"4 Claude metadata session", signal{body: members{"metadata": members{"session_id": claudeSession}}}, "metadata.session_id", claudeSession, true},
		{"5 Claude session header", signal{headers: map[string]string{"X-Claude-Session-Id": "claude-header"}}, "X-Claude-Session-Id", "claude-header", true},
		{"6 previous response", signal{body: members{"previous_response_id": "resp_1"}}, "previous_response_id", "resp_1", false},
		{"7 Google session header", signal{headers: map[string]string{"X-Goog-Session-Id": "google"}}, "X-Goog-Session-Id", "google", true},
		{"8 Roo or Cline task", signal{body: members{"task_id": "task-1"}}, "task_id", "task-1", true},
		{"9 conversation field", signal{body: members{"conversation_id": "conversation-1"}}, "conversation_id", "conversation-1", true},
		{"10 opening messages", signal{body: members{"messages": []any{members{"role": "user", "content": "Fix the parser"}}}}, session.SourceInferred, "", false},
		{"11 system prompt", signal{body: members{"system": "You are an agent."}}, session.SourceInferred, "", false},
	}
	evidence := map[string]string{
		"10 opening messages": session.InferredFromContent,
		"11 system prompt":    session.InferredFromSystemPrompt,
	}
	for i, level := range levels {
		t.Run(level.name, func(t *testing.T) {
			var remaining []signal
			for _, weaker := range levels[i:] {
				remaining = append(remaining, weaker.sent)
			}
			info := resolveSession(t, remaining...)
			require.Equal(t, level.source, info.Source)
			require.Equal(t, level.explicit, info.IsExplicit)
			require.Equal(t, evidence[level.name], info.Metadata[session.MetadataInferredFrom])
			if level.want != "" {
				require.Equal(t, level.want, info.ClientSessionID)
			} else {
				require.NotEmpty(t, info.ClientSessionID)
			}
		})
	}
	t.Run("12 nothing", func(t *testing.T) {
		info := resolveSession(t, signal{body: members{"model": "m"}})
		require.Empty(t, info.ClientSessionID)
		require.Empty(t, info.Source)
		require.False(t, info.IsExplicit)
		require.Equal(t, session.ClientTypeGeneric, info.ClientType)
	})

	t.Run("invalid value yields to the next source", func(t *testing.T) {
		info := resolveSession(t, signal{headers: map[string]string{"X-Session-Id": "a\x01b", "X-Goog-Session-Id": "google"}})
		require.Equal(t, "google", info.ClientSessionID)
	})
	t.Run("ordinary request ID is not a session", func(t *testing.T) {
		require.Empty(t, resolveSession(t, signal{headers: map[string]string{"X-Request-Id": "8f14e45f"}}).ClientSessionID)
	})
	// Bug 8: these signals were dropped when another field named the session.
	for _, tc := range []struct{ name, header, key string }{
		{"Roo task", "X-Roo-Task-Id", session.MetadataTaskID},
		{"Roo action", "X-Roo-Action-Id", session.MetadataActionID},
		{"Cline task", "X-Cline-Task-Id", session.MetadataTaskID},
		{"Hermes parent", "X-Hermes-Parent-Subagent-Id", session.MetadataParentSubagentID},
	} {
		t.Run("kept beside the session/"+tc.name, func(t *testing.T) {
			info := resolveSession(t, signal{headers: map[string]string{"X-Session-Id": "generic", tc.header: "value-1"}})
			require.Equal(t, "generic", info.ClientSessionID)
			require.Equal(t, "value-1", info.Metadata[tc.key])
		})
	}
}

// TestSessionInfo_IdentityPurpose keeps guessed identifiers away from stored
// conversation state. A wrong guess for routing costs a cache miss; for state it
// mixes two conversations.
func TestSessionInfo_IdentityPurpose(t *testing.T) {
	type grant struct {
		id string
		ok bool
	}
	user := signal{body: members{"messages": []any{members{"role": "user", "content": "hi"}}}}
	system := signal{body: members{"system": "You are an agent."}}
	opening, prompt := resolveSession(t, user).ClientSessionID, resolveSession(t, system).ClientSessionID
	none := grant{}

	for _, tc := range []struct {
		name                          string
		sent                          signal
		usage, routing, state, affine grant
	}{
		{
			"declared session",
			signal{headers: map[string]string{"X-Session-Id": "s"}},
			grant{"s", true},
			grant{"s", true},
			grant{"s", true},
			grant{"key:7|s", true},
		},
		{"opening messages", user, none, grant{opening, true}, none, grant{"key:7|" + opening, true}},
		{"system prompt only", system, none, none, none, grant{"key:7|" + prompt, true}},
		{
			"previous response",
			signal{body: members{"previous_response_id": "resp_1"}},
			none,
			grant{"resp_1", true},
			none,
			grant{"key:7|resp_1", true},
		},
		{
			"shared cache key",
			signal{body: members{"prompt_cache_key": "app"}},
			none,
			grant{"app", true},
			none,
			grant{"key:7|app", true},
		},
		{"nothing", signal{}, none, none, none, none},
	} {
		info := resolveSession(t, tc.sent)
		for name, want := range map[string]struct {
			purpose session.IdentityPurpose
			grant
		}{
			"usage log":     {session.UsageLog, tc.usage},
			"routing":       {session.Routing, tc.routing},
			"state access":  {session.StateAccess, tc.state},
			"affinity hint": {session.AffinityHint, tc.affine},
		} {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				id, ok := info.ForPurpose(want.purpose)
				require.Equal(t, want.grant, grant{id, ok})
			})
		}
	}

	t.Run("agents share routing but not state", func(t *testing.T) {
		parent := resolveSession(t, sessionClients[0].signal)
		agent := resolveSession(t, sessionClients[0].signal, signal{headers: map[string]string{"X-Claude-Code-Agent-Id": "reviewer"}})
		parentRoute, _ := parent.ForPurpose(session.Routing)
		agentRoute, _ := agent.ForPurpose(session.Routing)
		require.Equal(t, parentRoute, agentRoute)
		parentState, _ := parent.ForPurpose(session.StateAccess)
		agentState, ok := agent.ForPurpose(session.StateAccess)
		require.True(t, ok)
		require.NotEqual(t, parentState, agentState)
	})
	t.Run("no tenant no affinity", func(t *testing.T) {
		_, ok := session.SessionInfo{ClientSessionID: "s", IsExplicit: true}.ForPurpose(session.AffinityHint)
		require.False(t, ok)
	})
}

// TestSessionInfo_Hierarchy places requests in their session tree.
func TestSessionInfo_Hierarchy(t *testing.T) {
	for _, tc := range []struct {
		name                              string
		sent                              signal
		level                             session.Level
		id, parent, root, agent, fork, cp string
	}{
		{name: "top level", sent: sessionClients[0].signal, level: session.TopLevel, id: claudeSession},
		{
			name:  "Claude Code agent shares its session",
			sent:  signal{headers: map[string]string{"X-Claude-Code-Session-Id": claudeSession, "X-Claude-Code-Agent-Id": "reviewer"}},
			level: session.Agent, id: claudeSession, parent: claudeSession, root: claudeSession, agent: "reviewer",
		},
		{
			name:  "Codex child thread",
			sent:  signal{headers: map[string]string{"Session-Id": codexSession, "Thread-Id": "child", "X-Codex-Parent-Thread-Id": codexSession}},
			level: session.Agent, id: codexSession, parent: codexSession, root: codexSession, agent: "child",
		},
		{
			name:  "declared parent and root",
			sent:  signal{headers: map[string]string{"X-Session-Id": "leaf", "X-Parent-Session-Id": "middle"}, body: members{"root_session_id": "top"}},
			level: session.Agent, id: "leaf", parent: "middle", root: "top",
		},
		{
			name:  "Hermes subagent",
			sent:  signal{headers: map[string]string{"X-Hermes-Parent-Subagent-Id": "planner"}, body: members{"session_id": "child"}},
			level: session.Agent, id: "child", parent: "planner",
		},
		{
			name:  "fork",
			sent:  signal{headers: map[string]string{"X-Session-Id": "branch"}, body: members{"forked_from_id": "origin"}},
			level: session.Fork, id: "branch", parent: "origin", fork: "origin",
		},
		{
			name:  "compaction",
			sent:  signal{headers: map[string]string{"Session-Id": codexSession, "X-Codex-Turn-Metadata": `{"request_kind":"compaction","turn_id":"turn_9"}`}},
			level: session.Compaction, id: codexSession, cp: "turn_9",
		},
		{
			name:  "own identifier repeated as parent",
			sent:  signal{headers: map[string]string{"X-Session-Id": "s", "X-Parent-Session-Id": "s"}},
			level: session.TopLevel, id: "s",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := resolveSession(t, tc.sent)
			require.Equal(t, tc.level, info.Level())
			require.Equal(t,
				[]string{tc.id, tc.parent, tc.root, tc.agent, tc.fork, tc.cp},
				[]string{info.ClientSessionID, info.ParentSessionID, info.RootSessionID, info.AgentID, info.ForkID, info.CompactionID})
		})
	}
}

// TestSessionInfo_Observability describes a session in logs without printing an
// identifier, because identifiers link a person's requests.
func TestSessionInfo_Observability(t *testing.T) {
	fields := func(info session.SessionInfo) map[string]slog.Value {
		out := map[string]slog.Value{}
		for _, attr := range session.LogFields(info) {
			require.NotContains(t, out, attr.Key)
			out[attr.Key] = attr.Value
		}
		return out
	}
	agent := signal{headers: map[string]string{"X-Claude-Code-Agent-Id": "reviewer"}}
	info := resolveSession(t, sessionClients[0].signal, agent)

	t.Run("resolution", func(t *testing.T) {
		got := fields(info)
		require.Equal(t, "claude-code", got["client_type"].String())
		require.Equal(t, "key:7", got["caller_scope"].String())
		require.Equal(t, "metadata.user_id", got["session_source"].String())
		require.True(t, got["session_explicit"].Bool())
		require.Equal(t, "agent", got["session_level"].String())
	})
	t.Run("identifiers are digests", func(t *testing.T) {
		got := fields(info)
		for _, key := range []string{"session_sha256", "parent_session_sha256", "agent_sha256"} {
			require.NotEmpty(t, got[key].String(), key)
		}
		for key, value := range got {
			require.NotContains(t, value.String(), claudeSession, key)
			require.NotContains(t, value.String(), "reviewer", key)
		}
	})
	t.Run("one digest per conversation", func(t *testing.T) {
		require.Equal(t, fields(info)["session_sha256"].String(), fields(resolveSession(t, sessionClients[0].signal))["session_sha256"].String())
		require.NotEqual(t, fields(info)["session_sha256"].String(), fields(resolveSession(t, sessionClients[1].signal))["session_sha256"].String())
	})
	t.Run("absent signals are omitted", func(t *testing.T) {
		got := fields(resolveSession(t))
		require.Equal(t, "generic", got["client_type"].String())
		require.False(t, got["session_explicit"].Bool())
		for _, key := range []string{"session_sha256", "agent_sha256", "fork_sha256", "compaction_sha256", "inferred_from"} {
			require.NotContains(t, got, key)
		}
	})
	t.Run("client text is not logged as a kind", func(t *testing.T) {
		got := fields(resolveSession(t, signal{headers: map[string]string{"X-Openai-Subagent": "mail me at a@example.com"}}))
		require.Equal(t, "other", got["subagent_kind"].String())
	})
}

// TestSessionInfo_ClientContracts drives every client through the shapes one
// conversation takes. Turns, tools and retries keep its identity; forks and
// compactions are told apart from it.
func TestSessionInfo_ClientContracts(t *testing.T) {
	for _, client := range sessionClients {
		first := client.history("Fix the parser")
		base := resolveSession(t, client.signal, first)
		baseState, baseHasState := base.ForPurpose(session.StateAccess)

		t.Run(client.clientType+"/single turn", func(t *testing.T) {
			require.Equal(t, client.clientType, base.ClientType)
			require.Equal(t, client.source, base.Source)
			require.Equal(t, session.TopLevel, base.Level())
			require.Equal(t, "key:7", base.CallerScope)
			require.Equal(t, client.session != "", base.IsExplicit)
			require.Equal(t, client.session, baseState)
			require.Equal(t, client.session != "", baseHasState, "only a declared session may reach stored state")
			route, ok := base.ForPurpose(session.Routing)
			require.True(t, ok)
			require.Equal(t, base.ClientSessionID, route)
		})
		t.Run(client.clientType+"/multi turn", func(t *testing.T) {
			require.Equal(t, base, resolveSession(t, client.signal, client.history("Fix the parser", "Done", "Now the tests")))
		})
		t.Run(client.clientType+"/parallel tools", func(t *testing.T) {
			tools := client.parallelTools(t)
			info := resolveSession(t, client.signal, tools)
			require.Equal(t, resolveSession(t, client.signal, client.history("read both")), info)

			// The request must also survive conversion: both calls keep their results.
			target := defaultUpstream(messagesProtocol)
			if client.protocol == messagesProtocol {
				target = defaultUpstream(responsesProtocol)
			}
			steps := toolSteps(t, target.protocol, upstreamRequest(t, client.protocol, target, mustJSON(t, tools.body)))
			require.Len(t, steps, 4)
			require.Equal(t, steps[0].id, steps[2].id)
			require.Equal(t, steps[1].id, steps[3].id)
			require.NotEqual(t, steps[0].id, steps[1].id)
			require.Contains(t, steps[2].value, "alpha")
			require.Contains(t, steps[3].value, "bravo")
		})
		t.Run(client.clientType+"/fork", func(t *testing.T) {
			origin := client.session
			if origin == "" {
				origin = "origin"
			}
			info := resolveSession(t, client.signal, first, client.fork)
			require.Equal(t, session.Fork, info.Level())
			require.Equal(t, "branch", info.ClientSessionID)
			require.Equal(t, origin, info.ForkID)
			require.Equal(t, origin, info.ParentSessionID)
			state, ok := info.ForPurpose(session.StateAccess)
			require.True(t, ok)
			require.NotEqual(t, baseState, state, "a branch must not continue its origin's state")
		})
		t.Run(client.clientType+"/compaction", func(t *testing.T) {
			history := client.history("Fix the parser", "Done", "Summarize the conversation.")
			if client.prompt != "" {
				history = client.history("Fix the parser", "Done", client.prompt)
			}
			info := resolveSession(t, client.signal, history, client.compaction)
			require.Equal(t, session.Compaction, info.Level())
			require.Equal(t, base.ClientSessionID, info.ClientSessionID)
			require.Equal(t, base.Source, info.Source)
		})
		t.Run(client.clientType+"/retry", func(t *testing.T) {
			retry := signal{headers: map[string]string{"X-Stainless-Retry-Count": "1", "X-Request-Id": "8f14e45f"}}
			require.Equal(t, base, resolveSession(t, client.signal, first, retry))
		})
	}
}
