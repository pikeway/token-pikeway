package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/plugin-sdk/go/manifest"
)

// hooks_test.go checks the publication, failure policy, and bounds of gateway
// hooks with a controlled plugin transport. Real process behavior belongs to
// the provider tests.

// hookFixture answers hook calls with one configured function.
type hookFixture struct {
	mu     sync.Mutex // protects the observations
	calls  []string   // called plugin hooks in order
	seen   []HookCall // request identities in order
	bodies []string   // received contents in order
	ended  []string   // ended stream identities
	answer func(ctx context.Context, body []byte) (HookVerdict, error)
}

func (f *hookFixture) call(ctx context.Context, hook string, call HookCall, body []byte) (HookVerdict, error) {
	f.mu.Lock()
	f.calls = append(f.calls, hook)
	f.seen = append(f.seen, call)
	f.bodies = append(f.bodies, string(body))
	f.mu.Unlock()
	if f.answer == nil {
		return HookVerdict{}, nil
	}
	return f.answer(ctx, body)
}

// Request, Response, Event, and End record one call and return the configured answer.
func (f *hookFixture) Request(ctx context.Context, call HookCall, body []byte) (HookVerdict, error) {
	return f.call(ctx, "request", call, body)
}

func (f *hookFixture) Response(ctx context.Context, call HookCall, body []byte) (HookVerdict, error) {
	return f.call(ctx, "response", call, body)
}

func (f *hookFixture) Event(ctx context.Context, call HookCall, _ string, body []byte, _ int64) (HookVerdict, error) {
	return f.call(ctx, "stream", call, body)
}

func (f *hookFixture) End(_ context.Context, callID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ended = append(f.ended, callID)
	return nil
}

// keepReplacement accepts every replacement.
func keepReplacement(_, replacement []byte) ([]byte, error) { return replacement, nil }

// hookInstallation builds an enabled plugin with every hook, both permissions, and the given policy.
func hookInstallation(t *testing.T, id, gateway string) *Installation {
	t.Helper()
	item := managerInstallation(t, id, true)
	item.Manifest.Backend.Hooks = []string{manifest.HookRequest, manifest.HookResponse, manifest.HookStream}
	item.Manifest.Permissions = []string{manifest.PermissionGatewayRequest, manifest.PermissionGatewayResponse}
	item.GrantedPermissions = slices.Clone(item.Manifest.Permissions)
	item.Limits = json.RawMessage(`{"gateway":` + gateway + `}`)
	return item
}

// hookManager publishes installations whose processes answer through one transport.
func hookManager(t *testing.T, hooks HookTransport, items ...*Installation) (*Manager, *memoryInstallations, *processFixture) {
	t.Helper()
	manager, _, store, processes, _ := managerFixture(t, 8)
	processes.hooks = hooks
	manager.hooks.caller = func(pluginID string, userID int64) string { return pluginID + "-caller" }
	for _, item := range items {
		require.NoError(t, store.Save(t.Context(), item))
		require.NoError(t, manager.Sync(t.Context(), item.PluginID))
	}
	return manager, store, processes
}

// TestHooksNeedPermissionGroupAndActivation proves that a plugin sees traffic only
// with a declared hook, its granted permission, a selected group, and activation.
func TestHooksNeedPermissionGroupAndActivation(t *testing.T) {
	cases := map[string]func(*Installation){
		"no declared hook": func(item *Installation) { item.Manifest.Backend.Hooks = nil },
		"no permission":    func(item *Installation) { item.GrantedPermissions = []string{} },
		"no group":         func(item *Installation) { item.Limits = json.RawMessage(`{}`) },
		"disabled":         func(item *Installation) { item.Enabled = false },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			item := hookInstallation(t, "test.hooks", `{"group_ids":[7]}`)
			change(item)
			manager, _, _ := hookManager(t, &hookFixture{})
			manager.hooks.set(item.PluginID, item)
			require.False(t, manager.HooksActive())
			require.Nil(t, manager.OpenHooks(HookCall{GroupID: 7}, 1))
		})
	}
	item := hookInstallation(t, "test.hooks", `{"group_ids":[7]}`)
	item.GrantedPermissions = []string{manifest.PermissionGatewayRequest}
	manager, _, _ := hookManager(t, &hookFixture{})
	manager.hooks.set(item.PluginID, item)
	require.True(t, manager.HooksActive())
	require.Nil(t, manager.OpenHooks(HookCall{GroupID: 8}, 1), "another group must stay invisible")
	chain := manager.OpenHooks(HookCall{GroupID: 7}, 1)
	require.True(t, chain.Handles(manifest.HookRequest))
	require.False(t, chain.Handles(manifest.HookResponse), "one permission must not open the other direction")
	require.False(t, chain.Handles(manifest.HookStream))
}

// TestHookChainOrderAndIdentity passes each result to the next plugin and gives
// every plugin its own caller handle.
func TestHookChainOrderAndIdentity(t *testing.T) {
	fixture := &hookFixture{answer: func(_ context.Context, body []byte) (HookVerdict, error) {
		return HookVerdict{Body: append(bytes.Clone(body), '+')}, nil
	}}
	manager, _, _ := hookManager(t, fixture, hookInstallation(t, "test.zulu", `{"group_ids":[7]}`), hookInstallation(t, "test.alpha", `{"group_ids":[7]}`))
	chain := manager.OpenHooks(HookCall{GroupID: 7, Model: "m"}, 42)
	body, err := chain.Request(t.Context(), []byte("a"), keepReplacement)
	require.NoError(t, err)
	require.Equal(t, "a++", string(body))
	require.Equal(t, []string{"a", "a+"}, fixture.bodies)
	require.Equal(t, "test.alpha-caller", fixture.seen[0].Caller)
	require.Equal(t, "test.zulu-caller", fixture.seen[1].Caller)
	require.NotEmpty(t, fixture.seen[0].ID)
	require.Equal(t, fixture.seen[0].ID, fixture.seen[1].ID)
}

// TestHookFailurePolicy applies the administrator's choice to every kind of plugin failure.
func TestHookFailurePolicy(t *testing.T) {
	broken := errors.New("plugin crashed")
	failures := map[string]func(*hookFixture, *processFixture) HookCheck{
		"error": func(f *hookFixture, _ *processFixture) HookCheck {
			f.answer = func(context.Context, []byte) (HookVerdict, error) { return HookVerdict{}, broken }
			return keepReplacement
		},
		"stopped process": func(_ *hookFixture, p *processFixture) HookCheck {
			p.states["test.hooks"] = Status{State: StateFailed}
			return keepReplacement
		},
		"slow plugin": func(f *hookFixture, _ *processFixture) HookCheck {
			f.answer = func(ctx context.Context, _ []byte) (HookVerdict, error) {
				<-ctx.Done()
				return HookVerdict{}, ctx.Err()
			}
			return keepReplacement
		},
		"refused replacement": func(f *hookFixture, _ *processFixture) HookCheck {
			f.answer = func(context.Context, []byte) (HookVerdict, error) { return HookVerdict{Body: []byte("x")}, nil }
			return func(_, _ []byte) ([]byte, error) { return nil, broken }
		},
		"oversized replacement": func(f *hookFixture, _ *processFixture) HookCheck {
			f.answer = func(context.Context, []byte) (HookVerdict, error) {
				return HookVerdict{Body: make([]byte, maxHookBody+1)}, nil
			}
			return keepReplacement
		},
	}
	for name, prepare := range failures {
		for _, policy := range []string{HookFailureReject, HookFailureSkip} {
			t.Run(name+"/"+policy, func(t *testing.T) {
				fixture := &hookFixture{}
				manager, _, processes := hookManager(t, fixture, hookInstallation(t, "test.hooks", `{"group_ids":[7],"on_failure":"`+policy+`","timeout_ms":50}`))
				check := prepare(fixture, processes)
				body, err := manager.OpenHooks(HookCall{GroupID: 7}, 1).Request(t.Context(), []byte("original"), check)
				if policy == HookFailureReject {
					require.Error(t, err)
					require.Nil(t, body)
					var refusal *HookRefusal
					require.False(t, errors.As(err, &refusal), "a failure is not the plugin's decision")
					return
				}
				require.NoError(t, err)
				require.Equal(t, "original", string(body))
			})
		}
	}
}

// TestHookRefusalIgnoresFailurePolicy keeps a plugin's own decision under the skip policy.
func TestHookRefusalIgnoresFailurePolicy(t *testing.T) {
	fixture := &hookFixture{answer: func(context.Context, []byte) (HookVerdict, error) {
		return HookVerdict{Reject: &HookRefusal{Status: 200, Message: strings.Repeat("é", 600)}}, nil
	}}
	manager, _, _ := hookManager(t, fixture, hookInstallation(t, "test.hooks", `{"group_ids":[7],"on_failure":"skip"}`))
	_, err := manager.OpenHooks(HookCall{GroupID: 7}, 1).Request(t.Context(), []byte("{}"), keepReplacement)
	var refusal *HookRefusal
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, 403, refusal.Status, "only client errors can be chosen")
	require.Len(t, []rune(refusal.Message), maxHookMessage)
}

// TestHookOversizedContentNeverReachesPlugin applies the policy without sending the content.
func TestHookOversizedContentNeverReachesPlugin(t *testing.T) {
	fixture := &hookFixture{}
	manager, _, _ := hookManager(t, fixture, hookInstallation(t, "test.hooks", `{"group_ids":[7]}`))
	_, err := manager.OpenHooks(HookCall{GroupID: 7}, 1).Request(t.Context(), make([]byte, maxHookBody+1), keepReplacement)
	require.Error(t, err)
	require.Empty(t, fixture.calls)
}

// TestHookMemoryIsBounded admits two bodies of the maximum size and times out a third.
func TestHookMemoryIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		fixture := &hookFixture{answer: func(context.Context, []byte) (HookVerdict, error) {
			<-release
			return HookVerdict{}, nil
		}}
		manager, _, _ := hookManager(t, fixture, hookInstallation(t, "test.hooks", `{"group_ids":[7]}`))
		body := make([]byte, maxHookBody)
		results := make(chan error, 2)
		for range 2 {
			go func() {
				_, err := manager.OpenHooks(HookCall{GroupID: 7}, 1).Request(t.Context(), body, keepReplacement)
				results <- err
			}()
		}
		synctest.Wait()
		_, err := manager.OpenHooks(HookCall{GroupID: 7}, 1).Request(t.Context(), body, keepReplacement)
		require.ErrorIs(t, err, ErrPluginBusy)
		require.Len(t, fixture.calls, 2)
		close(release)
		require.NoError(t, <-results)
		require.NoError(t, <-results)
	})
}

// TestHookStreamSkipsFailedPlugin continues a stream without a plugin that lost
// an event, and ends the plugin's stream state once.
func TestHookStreamSkipsFailedPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := &hookFixture{}
		fixture.answer = func(_ context.Context, body []byte) (HookVerdict, error) {
			switch string(body) {
			case "drop":
				return HookVerdict{Drop: true}, nil
			case "fail":
				return HookVerdict{}, errors.New("lost event")
			}
			return HookVerdict{}, nil
		}
		manager, _, _ := hookManager(t, fixture, hookInstallation(t, "test.hooks", `{"group_ids":[7],"on_failure":"skip"}`))
		chain := manager.OpenHooks(HookCall{GroupID: 7}, 1)
		results := make([]string, 0, 4)
		for _, event := range []string{"one", "drop", "fail", "later"} {
			body, err := chain.Event(t.Context(), "", []byte(event), keepReplacement)
			require.NoError(t, err)
			results = append(results, string(body))
		}
		require.Equal(t, []string{"one", "", "fail", "later"}, results)
		require.Equal(t, []string{"one", "drop", "fail"}, fixture.bodies, "a failed plugin must not see a stream with a gap")
		chain.Close()
		chain.Close()
		synctest.Wait()
		require.Equal(t, []string{fixture.seen[0].ID}, fixture.ended)
	})
}

// TestHookPolicyOutlivesProcessFailure keeps a required plugin in force while it
// is down, and ends its part as soon as the administrator disables it.
func TestHookPolicyOutlivesProcessFailure(t *testing.T) {
	item := hookInstallation(t, "test.hooks", `{"group_ids":[7]}`)
	manager, store, processes := hookManager(t, &hookFixture{}, item)
	chain := manager.OpenHooks(HookCall{GroupID: 7}, 1)
	processes.states["test.hooks"] = Status{State: StateFailed}
	require.True(t, manager.HooksActive())
	_, err := chain.Request(t.Context(), []byte("{}"), keepReplacement)
	require.Error(t, err)
	item.Enabled = false
	require.NoError(t, store.Save(t.Context(), item))
	require.NoError(t, manager.Sync(t.Context(), item.PluginID))
	require.False(t, manager.HooksActive())
	body, err := chain.Response(t.Context(), []byte("{}"), keepReplacement)
	require.NoError(t, err)
	require.Equal(t, "{}", string(body), "an open request must follow the new policy")
}

// TestHookPoliciesPrecedeStartup refuses traffic from the first request while
// plugin processes are still starting.
func TestHookPoliciesPrecedeStartup(t *testing.T) {
	manager, _, store, _, _ := managerFixture(t, 8)
	require.NoError(t, store.Save(t.Context(), hookInstallation(t, "test.hooks", `{"group_ids":[7]}`)))
	require.NoError(t, manager.Start(t.Context()))
	t.Cleanup(func() { _ = manager.Stop(context.Background()) })
	require.True(t, manager.HooksActive())
}

// TestHookWarningsAreLimited logs one failure per interval.
func TestHookWarningsAreLimited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager, _, _, _, _ := managerFixture(t, 1)
		var output bytes.Buffer
		manager.hooks.logger = testLogger(&output)
		entry := &hookEntry{pluginID: "test.hooks"}
		for range 5 {
			manager.hooks.warn(entry, manifest.HookRequest, errors.New("failure"))
		}
		require.Equal(t, 1, strings.Count(output.String(), "\n"))
		time.Sleep(hookWarnInterval)
		manager.hooks.warn(entry, manifest.HookRequest, errors.New("failure"))
		require.Equal(t, 2, strings.Count(output.String(), "\n"))
	})
}

// BenchmarkHooksInactive measures the lookup that every request pays without a hook.
func BenchmarkHooksInactive(b *testing.B) {
	manager := &Manager{}
	for b.Loop() {
		if manager.HooksActive() {
			b.Fatal("unexpected hook")
		}
	}
}
