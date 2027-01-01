package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/plugin"
	"github.com/TokenFlux/TokenRouter/internal/usage"
	"github.com/TokenFlux/TokenRouter/plugin-sdk/go/index"
	"github.com/TokenFlux/TokenRouter/plugin-sdk/go/manifest"
)

// gateway_traffic_hook_scenario_test.go runs plugin hooks through the assembled
// gateway: the real plugin manager and its policy, the adapter in
// traffic_hooks.go, the placement in gateway/httpapi/traffic_hook*.go, and every
// model entry that calls it. The plugin itself is a function; real plugin
// processes belong to the plugin provider tests.

const (
	hookPluginID = "test.hooks"
	hookSecret   = "SECRET-WORD"
)

// hookPlugin is one installed plugin whose process is a function in this test.
type hookPlugin struct {
	plugin.InstallationStore // writes are not used
	item                     *plugin.Installation
	status                   plugin.Status // process observation
	answer                   func(hook string, body []byte) (plugin.HookVerdict, error)
	mu                       sync.Mutex        // protects the observations
	calls                    []plugin.HookCall // hook calls in order
	hooks                    []string          // hook names in order
	bodies                   []string          // received contents in order
}

// List and Get read the single installation.
func (p *hookPlugin) List(context.Context) ([]plugin.Installation, error) {
	return []plugin.Installation{*p.item}, nil
}

func (p *hookPlugin) Get(context.Context, string) (*plugin.Installation, error) { return p.item, nil }

// Ensure, Prune, and Remove satisfy package access without files.
func (*hookPlugin) Ensure(context.Context, plugin.PackageRef) (plugin.Package, error) {
	return plugin.Package{Directory: "/fixture", Executable: "/fixture/plugin"}, nil
}
func (*hookPlugin) Prune(context.Context, string, ...plugin.PackageRef) error { return nil }
func (*hookPlugin) Remove(context.Context, string) error                      { return nil }

// Supervision always reports the configured state.
func (p *hookPlugin) Replace(context.Context, plugin.ProcessSpec) error     { return nil }
func (p *hookPlugin) ApplyConfig(context.Context, plugin.ProcessSpec) error { return nil }
func (p *hookPlugin) Stop(context.Context, string) error                    { return nil }
func (p *hookPlugin) StopAll(context.Context) error                         { return nil }
func (p *hookPlugin) Status(string) plugin.Status                           { return p.status }

// Acquire and AcquireHook admit calls while the process runs.
func (p *hookPlugin) Acquire(ctx context.Context, id string) (*plugin.Lease, error) {
	return p.AcquireHook(ctx, id)
}

func (p *hookPlugin) AcquireHook(context.Context, string) (*plugin.Lease, error) {
	if p.status.State != plugin.StateRunning {
		return nil, plugin.ErrPluginUnavailable
	}
	return plugin.NewLease(&plugin.Conn{Hooks: p}, "1.0.0", func() {}), nil
}

func (p *hookPlugin) call(hook string, call plugin.HookCall, body []byte) (plugin.HookVerdict, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls, p.hooks, p.bodies = append(p.calls, call), append(p.hooks, hook), append(p.bodies, string(body))
	return p.answer(hook, body)
}

// Request, Response, Event, and End are the plugin's hook endpoints.
func (p *hookPlugin) Request(_ context.Context, call plugin.HookCall, body []byte) (plugin.HookVerdict, error) {
	return p.call(manifest.HookRequest, call, body)
}

func (p *hookPlugin) Response(_ context.Context, call plugin.HookCall, body []byte) (plugin.HookVerdict, error) {
	return p.call(manifest.HookResponse, call, body)
}

func (p *hookPlugin) Event(_ context.Context, call plugin.HookCall, _ string, body []byte, _ int64) (plugin.HookVerdict, error) {
	return p.call(manifest.HookStream, call, body)
}
func (*hookPlugin) End(context.Context, string) error { return nil }

// forget clears the observations.
func (p *hookPlugin) forget() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls, p.hooks, p.bodies = nil, nil, nil
}

// swapVerdict answers with one text replaced, or keeps content without it.
func swapVerdict(body []byte, from, to string) (plugin.HookVerdict, error) {
	if !bytes.Contains(body, []byte(from)) {
		return plugin.HookVerdict{}, nil
	}
	return plugin.HookVerdict{Body: bytes.ReplaceAll(body, []byte(from), []byte(to))}, nil
}

// newHookLab installs the plugin for the lab group unless the policy names another one.
func newHookLab(t *testing.T, up *historyUpstream, target historyTarget, policy string, answer func(string, []byte) (plugin.HookVerdict, error)) (*hookPlugin, *protocolLabRouter, *httptest.Server) {
	t.Helper()
	declaration, err := manifest.Parse([]byte(`{"schemaVersion":1,"id":"` + hookPluginID + `","version":"1.0.0","apiVersion":1,"minHostVersion":"0.5.0","name":{"en":"Test"},"description":{"en":"Test plugin"},"publisher":{"name":"Test"},"license":"MIT","permissions":["gateway.request","gateway.response"],"backend":{"executable":"bin/plugin","hooks":["request","response","stream"]}}`))
	require.NoError(t, err)
	p := &hookPlugin{status: plugin.Status{State: plugin.StateRunning}, answer: answer, item: &plugin.Installation{
		PluginID: hookPluginID, Enabled: true, Limits: json.RawMessage(`{"gateway":` + policy + `}`),
		VersionSnapshot: plugin.VersionSnapshot{
			Version: "1.0.0", Source: plugin.SourceUpload, Manifest: declaration, ManifestSHA256: strings.Repeat("a", 64),
			Config: map[string]any{}, GrantedPermissions: declaration.Permissions, Artifacts: map[string]index.Artifact{runtime.GOOS + "/" + runtime.GOARCH: {SHA256: strings.Repeat("b", 64), Size: 1}},
		},
	}}
	manager := plugin.NewManager(plugin.ManagerOptions{
		Enabled: true, MaxRunning: 1, HostVersion: "0.11.0", StateRoot: t.TempDir(),
		HookCaller: func(string, int64) string { return "opaque" },
	}, p, p, p, plugin.NewConfiguration(nil, false), slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, manager.Start(t.Context()))
	require.NoError(t, manager.Sync(t.Context(), hookPluginID))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = manager.Stop(ctx)
	})
	lab, gw := newHistoryLab(t, up, target, func(o *labOptions) { o.TrafficHooks = provideTrafficHooks(manager) })
	return p, lab, gw
}

// hookEntries names one request with the secret word per model entry of a target.
func hookEntries(target historyTarget) []historyCase {
	const (
		responses = `{"model":"gpt-5","input":"SECRET-WORD"}`
		messages  = `{"model":"claude-sonnet-4-5","max_tokens":10,"messages":[{"role":"user","content":"SECRET-WORD"}]}`
		chat      = `{"model":"gpt-4o","messages":[{"role":"user","content":"SECRET-WORD"}]}`
		gemini    = `{"contents":[{"role":"user","parts":[{"text":"SECRET-WORD"}]}]}`
	)
	streamed := func(body string) string { return strings.Replace(body, `,`, `,"stream":true,`, 1) }
	cases := []historyCase{
		{name: "responses", path: "/v1/responses", body: responses},
		{name: "responses stream", path: "/v1/responses", body: streamed(responses)},
		{name: "chat", path: "/v1/chat/completions", body: chat},
		{name: "chat stream", path: "/v1/chat/completions", body: streamed(chat)},
		{name: "completions", path: "/v1/completions", body: `{"model":"gpt-4o","prompt":"SECRET-WORD"}`},
		{name: "messages", path: "/v1/messages", body: messages},
		{name: "messages stream", path: "/v1/messages", body: streamed(messages)},
		{name: "gemini", path: "/v1beta/models/gemini-2.5-pro:generateContent", body: gemini},
		{name: "gemini stream", path: "/v1beta/models/gemini-2.5-pro:streamGenerateContent", body: gemini},
	}
	switch target.name {
	case "openai_apikey":
		cases = append(cases,
			historyCase{name: "compact", path: "/v1/responses/compact", body: responses},
			historyCase{name: "input tokens", path: "/v1/responses/input_tokens", body: responses},
		)
	case "anthropic_apikey":
		cases = append(cases, historyCase{name: "count tokens", path: "/v1/messages/count_tokens", body: messages})
	}
	return cases
}

// billed waits for the single usage row of the last request and removes it.
func billed(t *testing.T, lab *protocolLabRouter) usage.UsageLog {
	t.Helper()
	defer lab.ResetUsageLogs()
	require.Eventually(t, func() bool { return len(lab.UsageLogs()) == 1 }, 5*time.Second, 5*time.Millisecond)
	return lab.UsageLogs()[0]
}

// requireBilled checks that a request is billed with the numbers of historyUpstream.
func requireBilled(t *testing.T, lab *protocolLabRouter) {
	t.Helper()
	row := billed(t, lab)
	require.Equal(t, 3, row.InputTokens)
	require.Equal(t, 2, row.OutputTokens)
}

// TestTrafficHooksReachEveryEntry changes the request before the upstream sees
// it and the reply before the client sees it, in every protocol and on native
// and converted accounts. The bill equals the one of a gateway without hooks.
func TestTrafficHooksReachEveryEntry(t *testing.T) {
	for _, target := range historyTargets() {
		if strings.HasPrefix(target.name, "openai_ws") {
			continue
		}
		t.Run(target.name, func(t *testing.T) {
			up := newHistoryUpstream(t)
			p, lab, gw := newHookLab(t, up, target, `{"group_ids":[42]}`, func(hook string, body []byte) (plugin.HookVerdict, error) {
				if hook == manifest.HookRequest {
					return swapVerdict(body, hookSecret, "[gone]")
				}
				return swapVerdict(body, `"ok"`, `"CHANGED"`)
			})
			plain, plainGateway := newHistoryLab(t, up, target)
			for _, c := range hookEntries(target) {
				t.Run(c.name, func(t *testing.T) {
					status, reply := postHistory(t, plainGateway, clientLabSyntheticAPIKey, c.path, c.body)
					require.Equal(t, http.StatusOK, status, reply)
					p.forget()
					forwarded := up.take() != ""
					status, reply = postHistory(t, gw, clientLabSyntheticAPIKey, c.path, c.body)
					require.Equal(t, http.StatusOK, status, reply)
					sent := up.take()
					require.NotContains(t, sent, hookSecret)
					require.Equal(t, forwarded, strings.Contains(sent, "[gone]"), "some accounts count tokens locally")
					require.Equal(t, manifest.HookRequest, p.hooks[0])
					call := p.calls[0]
					require.Equal(t, int64(42), call.GroupID)
					require.Equal(t, "opaque", call.Caller)
					require.NotEmpty(t, call.Model)
					if strings.Contains(c.path, "_tokens") {
						require.Equal(t, "count_tokens", call.Operation)
						require.Len(t, p.hooks, 1, "a count has no reply hook")
						require.Empty(t, lab.UsageLogs())
						return
					}
					require.Equal(t, strings.HasSuffix(c.name, "stream"), call.Stream)
					want := manifest.HookResponse
					if call.Stream {
						want = manifest.HookStream
					}
					require.Equal(t, want, p.hooks[1])
					for _, body := range p.bodies {
						require.NotContains(t, body, clientLabSyntheticAPIKey)
					}
					require.Contains(t, reply, "CHANGED", fmt.Sprint(p.bodies))
					expected, got := billed(t, plain), billed(t, lab)
					require.Equal(t, [3]any{expected.InputTokens, expected.OutputTokens, expected.ActualCost}, [3]any{got.InputTokens, got.OutputTokens, got.ActualCost})
				})
			}
		})
	}
}

// TestTrafficHooksRunBeforeChecks lets a plugin ask for things that the client
// may not have. Every check sees the changed request.
func TestTrafficHooksRunBeforeChecks(t *testing.T) {
	target := historyTargets()[0]
	up := newHistoryUpstream(t)
	var replacement string
	_, lab, gw := newHookLab(t, up, target, `{"group_ids":[42]}`, func(hook string, _ []byte) (plugin.HookVerdict, error) {
		if hook != manifest.HookRequest {
			return plugin.HookVerdict{}, nil
		}
		return plugin.HookVerdict{Body: []byte(replacement)}, nil
	})
	for name, c := range map[string]struct {
		path, body, replacement, code string
		status                        int
	}{
		"history of another user":  {"/v1/responses", `{"model":"gpt-5","input":"hi"}`, `{"model":"gpt-5","input":"hi","conversation":"conv_victim"}`, "unsupported_response_state", 400},
		"file of another user":     {"/v1/responses", `{"model":"gpt-5","input":"hi"}`, responsesResourceCases()[1].body, "unsupported_response_state", 400},
		"other model":              {"/v1/responses", `{"model":"gpt-5","input":"hi"}`, `{"model":"gpt-4o","input":"hi"}`, "gateway_extension_unavailable", 503},
		"other stream choice":      {"/v1/chat/completions", `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`, `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`, "gateway_extension_unavailable", 503},
		"messages of another user": {"/v1/messages", `{"model":"claude-sonnet-4-5","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`, `{"model":"claude-sonnet-4-5","max_tokens":10,"container":"container_victim","messages":[{"role":"user","content":"hi"}]}`, "unsupported_response_state", 400},
		"invalid messages":         {"/v1/messages/count_tokens", `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hi"}]}`, `{"model":"claude-sonnet-4-5","messages":7}`, "", 400},
	} {
		t.Run(name, func(t *testing.T) {
			replacement = c.replacement
			status, reply := postHistory(t, gw, labOtherUserAPIKey, c.path, c.body)
			require.Equal(t, c.status, status, reply)
			require.Equal(t, c.code, gjson.Get(reply, "error.code").String(), reply)
			require.Empty(t, up.take())
			require.Empty(t, lab.UsageLogs())
		})
	}
}

// TestTrafficHooksCannotHideUsage keeps the client's usage and the bill equal to
// the upstream report whatever a plugin returns.
func TestTrafficHooksCannotHideUsage(t *testing.T) {
	up := newHistoryUpstream(t)
	_, lab, gw := newHookLab(t, up, historyTargets()[0], `{"group_ids":[42]}`, func(hook string, body []byte) (plugin.HookVerdict, error) {
		if hook == manifest.HookRequest {
			return plugin.HookVerdict{}, nil
		}
		return swapVerdict(body, `_tokens":`, `_tokens":900`)
	})
	status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, "/v1/responses", `{"model":"gpt-5","input":"hi"}`)
	require.Equal(t, http.StatusOK, status, reply)
	require.Equal(t, int64(3), gjson.Get(reply, "usage.input_tokens").Int(), reply)
	require.Equal(t, int64(2), gjson.Get(reply, "usage.output_tokens").Int(), reply)
	requireBilled(t, lab)
}

// TestTrafficHookFailures covers a crashed plugin under both policies, a
// refusal, and failures after the upstream has answered.
func TestTrafficHookFailures(t *testing.T) {
	const body = `{"model":"gpt-5","input":"hi"}`
	const streamed = `{"model":"gpt-5","stream":true,"input":"hi"}`
	down := func(failing string) func(string, []byte) (plugin.HookVerdict, error) {
		return func(hook string, _ []byte) (plugin.HookVerdict, error) {
			if hook == failing {
				return plugin.HookVerdict{}, errors.New("plugin process exited")
			}
			return plugin.HookVerdict{}, nil
		}
	}
	lab := func(t *testing.T, policy string, answer func(string, []byte) (plugin.HookVerdict, error)) (*historyUpstream, *hookPlugin, *protocolLabRouter, *httptest.Server) {
		up := newHistoryUpstream(t)
		p, router, gw := newHookLab(t, up, historyTargets()[0], policy, answer)
		return up, p, router, gw
	}
	t.Run("required request hook", func(t *testing.T) {
		up, _, router, gw := lab(t, `{"group_ids":[42]}`, down(manifest.HookRequest))
		status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, "/v1/responses", body)
		require.Equal(t, http.StatusServiceUnavailable, status)
		require.Equal(t, "gateway_extension_unavailable", gjson.Get(reply, "error.code").String())
		require.NotContains(t, reply, "exited")
		require.Empty(t, up.take())
		require.Empty(t, router.UsageLogs())
		require.False(t, router.FeedbackSnapshot(700).HasFeedback, "a plugin failure is not the provider's")
	})
	t.Run("stopped process", func(t *testing.T) {
		up, p, _, gw := lab(t, `{"group_ids":[42]}`, down(""))
		p.status = plugin.Status{State: plugin.StateFailed}
		status, _ := postHistory(t, gw, clientLabSyntheticAPIKey, "/v1/responses", body)
		require.Equal(t, http.StatusServiceUnavailable, status)
		require.Empty(t, up.take())
	})
	t.Run("optional hooks", func(t *testing.T) {
		_, _, router, gw := lab(t, `{"group_ids":[42],"on_failure":"skip"}`, func(string, []byte) (plugin.HookVerdict, error) {
			return plugin.HookVerdict{}, errors.New("plugin process exited")
		})
		for _, request := range []string{body, streamed} {
			status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, "/v1/responses", request)
			require.Equal(t, http.StatusOK, status)
			require.Contains(t, reply, `"ok"`)
			requireBilled(t, router)
		}
	})
	t.Run("refusal", func(t *testing.T) {
		up, _, router, gw := lab(t, `{"group_ids":[42],"on_failure":"skip"}`, func(string, []byte) (plugin.HookVerdict, error) {
			return plugin.HookVerdict{Reject: &plugin.HookRefusal{Status: 451, Message: "blocked phrase"}}, nil
		})
		status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, "/v1/responses", body)
		require.Equal(t, 451, status)
		require.Equal(t, "blocked phrase", gjson.Get(reply, "error.message").String())
		require.Empty(t, up.take())
		require.Empty(t, router.UsageLogs())
	})
	t.Run("required reply hook", func(t *testing.T) {
		up, _, router, gw := lab(t, `{"group_ids":[42]}`, down(manifest.HookResponse))
		status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, "/v1/responses", body)
		require.Equal(t, http.StatusServiceUnavailable, status)
		require.NotContains(t, reply, `"ok"`)
		require.Equal(t, 1, strings.Count(up.take(), `"input"`), "the upstream is asked once")
		requireBilled(t, router)
	})
	t.Run("required stream hook", func(t *testing.T) {
		up, _, router, gw := lab(t, `{"group_ids":[42]}`, down(manifest.HookStream))
		status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, "/v1/responses", streamed)
		require.Equal(t, http.StatusOK, status)
		require.Contains(t, reply, "response.failed")
		require.NotContains(t, reply, `"ok"`)
		require.Equal(t, 1, strings.Count(up.take(), `"input"`), "started output is never replayed")
		requireBilled(t, router)
	})
}

// TestTrafficHooksStayInTheirGroups shows a plugin of another group nothing.
func TestTrafficHooksStayInTheirGroups(t *testing.T) {
	up := newHistoryUpstream(t)
	p, _, gw := newHookLab(t, up, historyTargets()[0], `{"group_ids":[43]}`, func(string, []byte) (plugin.HookVerdict, error) {
		return plugin.HookVerdict{}, errors.New("must not run")
	})
	status, reply := postHistory(t, gw, clientLabSyntheticAPIKey, "/v1/responses", `{"model":"gpt-5","input":"hi"}`)
	require.Equal(t, http.StatusOK, status, reply)
	require.Empty(t, p.hooks)
}

// TestTrafficHooksOnWebSockets runs every frame of a connection through the
// hooks on dedicated, pooled, and HTTP-bridged transports.
func TestTrafficHooksOnWebSockets(t *testing.T) {
	for _, target := range historyTargets() {
		if target.platform != "openai" || target.name == "openai_chat" {
			continue
		}
		t.Run(target.name, func(t *testing.T) {
			up := newHistoryUpstream(t)
			_, lab, gw := newHookLab(t, up, target, `{"group_ids":[42]}`, func(hook string, body []byte) (plugin.HookVerdict, error) {
				if bytes.Contains(body, []byte("FORBIDDEN")) {
					return plugin.HookVerdict{Reject: &plugin.HookRefusal{Status: 403, Message: "blocked phrase"}}, nil
				}
				if hook == manifest.HookRequest {
					return swapVerdict(body, hookSecret, "[gone]")
				}
				return swapVerdict(body, `"ok"`, `"CHANGED"`)
			})
			conn := dialHistory(t, gw, clientLabSyntheticAPIKey)
			for range 2 {
				require.NoError(t, conn.Write(t.Context(), websocket.MessageText, historyFrame(`{"model":"gpt-5","input":[{"type":"message","role":"user","content":"SECRET-WORD"}]}`)))
				event := readHookTerminal(t, conn)
				require.Contains(t, event, "CHANGED")
				require.Equal(t, int64(3), gjson.Get(event, "response.usage.input_tokens").Int())
				sent := up.take()
				require.NotContains(t, sent, hookSecret)
				require.Contains(t, sent, "[gone]")
				requireBilled(t, lab)
			}
			require.NoError(t, conn.Write(t.Context(), websocket.MessageText, historyFrame(`{"model":"gpt-5","input":"FORBIDDEN"}`)))
			event := readHookTerminal(t, conn)
			require.Equal(t, "request_rejected_by_extension", gjson.Get(event, "error.code").String(), event)
			_, _, err := conn.Read(t.Context())
			requireHistoryClose(t, err, "blocked phrase")
			require.Empty(t, up.take())
			require.Empty(t, lab.UsageLogs())
		})
	}
}

// readHookTerminal returns the event that ends the current turn.
func readHookTerminal(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for {
		_, data, err := conn.Read(ctx)
		require.NoError(t, err)
		switch gjson.GetBytes(data, "type").String() {
		case "response.completed", "response.failed", "error":
			return string(data)
		}
	}
}
