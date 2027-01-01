package provider

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/plugin"
)

// gateway_hook_scenario_test.go sends model-traffic hooks to a real plugin
// process. Markers inside the content select one fault per call, which proves
// that faults stay inside their call and that the process transport keeps
// verdicts, identity, and stream state intact.

// TestGatewayHookVerdicts carries every verdict across the process boundary.
func TestGatewayHookVerdicts(t *testing.T) {
	processes, spec := runtimeFixture(t, "hooks")
	waitRuntimeState(t, processes, spec.PluginID, plugin.StateRunning)
	hooks := acquireHooks(t, processes, spec.PluginID)
	ctx := t.Context()
	call := plugin.HookCall{ID: "call-1", Protocol: "openai_responses", Operation: "generate", Model: "gpt-5", Stream: true, GroupID: 7, Caller: "handle"}

	verdict, err := hooks.Request(ctx, call, []byte(`{"text":"plain"}`))
	require.NoError(t, err)
	require.Empty(t, verdict)

	verdict, err = hooks.Request(ctx, call, []byte(`{"text":"[[swap]]"}`))
	require.NoError(t, err)
	require.JSONEq(t, `{"text":"SWAPPED"}`, string(verdict.Body))

	verdict, err = hooks.Response(ctx, call, []byte(`{"text":"[[reject]]"}`))
	require.NoError(t, err)
	require.Equal(t, &plugin.HookRefusal{Status: 451, Message: "refused by the fixture"}, verdict.Reject)

	verdict, err = hooks.Event(ctx, call, "delta", []byte(`{"text":"[[drop]]"}`), 0)
	require.NoError(t, err)
	require.True(t, verdict.Drop)

	verdict, err = hooks.Event(ctx, call, "delta", []byte(`{"text":"[[who]]"}`), 1)
	require.NoError(t, err)
	for _, part := range []string{`openai_responses`, `gpt-5`, `handle`, `\"seen\":2`} {
		require.Contains(t, string(verdict.Body), part)
	}

	require.NoError(t, hooks.End(ctx, call.ID))
	verdict, err = hooks.Event(ctx, call, "delta", []byte(`{"text":"[[who]]"}`), 2)
	require.NoError(t, err)
	require.Contains(t, string(verdict.Body), `\"seen\":1`, "an ended stream must not keep its filter")
}

// TestGatewayHookCarriesLargeContent accepts the largest body in both directions.
func TestGatewayHookCarriesLargeContent(t *testing.T) {
	processes, spec := runtimeFixture(t, "hooks")
	waitRuntimeState(t, processes, spec.PluginID, plugin.StateRunning)
	hooks := acquireHooks(t, processes, spec.PluginID)
	body := append([]byte(`{"text":"[[swap]]`), bytes.Repeat([]byte("a"), 12<<20-64)...)
	body = append(body, `"}`...)
	verdict, err := hooks.Request(t.Context(), plugin.HookCall{ID: "large"}, body)
	require.NoError(t, err)
	require.Len(t, verdict.Body, len(body)-1)
}

// TestGatewayHookFaultsStayInTheirCall keeps the process usable after errors,
// panics, and expired deadlines.
func TestGatewayHookFaultsStayInTheirCall(t *testing.T) {
	processes, spec := runtimeFixture(t, "hooks")
	started := waitRuntimeState(t, processes, spec.PluginID, plugin.StateRunning)
	hooks := acquireHooks(t, processes, spec.PluginID)
	call := plugin.HookCall{ID: "faults"}
	for _, marker := range []string{"error", "panic"} {
		_, err := hooks.Request(t.Context(), call, []byte(`{"text":"[[`+marker+`]]"}`))
		require.Error(t, err, marker)
		require.NotContains(t, err.Error(), "fixture", "plugin text must stay out of host errors")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	begin := time.Now()
	_, err := hooks.Request(ctx, call, []byte(`{"text":"[[sleep]]"}`))
	require.ErrorIs(t, err, plugin.ErrPluginTimeout)
	require.Less(t, time.Since(begin), 5*time.Second)

	_, err = hooks.Request(t.Context(), call, []byte(`{"text":"plain"}`))
	require.NoError(t, err)
	require.Equal(t, started.PID, processes.Status(spec.PluginID).PID)
}

// TestGatewayHookSurvivesProcessExit fails the running call and serves the next
// one from the restarted process.
func TestGatewayHookSurvivesProcessExit(t *testing.T) {
	processes, spec := runtimeFixture(t, "hooks")
	started := waitRuntimeState(t, processes, spec.PluginID, plugin.StateRunning)
	lease, err := processes.AcquireHook(t.Context(), spec.PluginID)
	require.NoError(t, err)
	_, err = lease.Conn.Hooks.Request(t.Context(), plugin.HookCall{ID: "exit"}, []byte(`{"text":"[[exit]]"}`))
	require.Error(t, err)
	lease.Release()
	require.Eventually(t, func() bool {
		state := processes.Status(spec.PluginID)
		return state.State == plugin.StateRunning && state.PID != started.PID
	}, 20*time.Second, 5*time.Millisecond)
	_, err = acquireHooks(t, processes, spec.PluginID).Request(t.Context(), plugin.HookCall{ID: "next"}, []byte(`{}`))
	require.NoError(t, err)
}

// TestGatewayHookLeases admits hooks beside a full request capacity and makes
// a stop wait for the call in progress.
func TestGatewayHookLeases(t *testing.T) {
	processes, spec := runtimeFixture(t, "hooks")
	waitRuntimeState(t, processes, spec.PluginID, plugin.StateRunning)
	held := holdRequestCapacity(t, processes, spec.PluginID)
	lease, err := processes.AcquireHook(t.Context(), spec.PluginID)
	require.NoError(t, err)
	for _, request := range held {
		request.Release()
	}
	stopped := make(chan error, 1)
	go func() { stopped <- processes.Stop(context.Background(), spec.PluginID) }()
	waitRuntimeState(t, processes, spec.PluginID, plugin.StateDraining)
	_, err = processes.AcquireHook(t.Context(), spec.PluginID)
	require.True(t, errors.Is(err, plugin.ErrPluginRestarting) || errors.Is(err, plugin.ErrPluginUnavailable), "%v", err)
	_, err = lease.Conn.Hooks.Request(t.Context(), plugin.HookCall{ID: "draining"}, []byte(`{}`))
	require.NoError(t, err)
	lease.Release()
	require.NoError(t, <-stopped)
}

// acquireHooks holds one hook lease until the test ends.
func acquireHooks(t *testing.T, processes *Processes, id string) plugin.HookTransport {
	t.Helper()
	lease, err := processes.AcquireHook(t.Context(), id)
	require.NoError(t, err)
	t.Cleanup(lease.Release)
	require.NotNil(t, lease.Conn.Hooks)
	return lease.Conn.Hooks
}
