package failover

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// request_filtered_test.go verifies filtered failure retry metadata and context binding.

func TestOpenAIRequestFilteredFailureSwitchSemantics(t *testing.T) {
	err := NewOpenAIRequestFilteredFailure(NextProviderRetry)
	require.Equal(t, 400, err.StatusCode)
	require.Equal(t, OpenAIRequestFilteredReason, err.Reason)
	require.Equal(t, GatewayFailureScopeRequest, err.Scope)
	require.True(t, err.ShouldRetryNextProvider())
	require.False(t, err.RetryableOnSameProvider)
	require.Empty(t, err.ResponseBody)
	require.Empty(t, err.ResponseHeaders)
	require.False(t, IsProviderFault(err, err.StatusCode))

	state := NewFailoverState[*UpstreamFailoverError](1)
	decision := state.Recover(context.Background(), nil, Recovery{ProviderID: 11, RetryLimit: 3}, err)
	require.Equal(t, SwitchProvider, decision.Action)
	require.Equal(t, 1, state.SwitchCount)
	require.Contains(t, state.FailedProviderIDs, int64(11))

	// A second filtered failure on the alternate cannot switch again within budget.
	state.LastFailoverErr = err
	second := state.Switch(context.Background(), 12)
	require.Equal(t, Stop, second.Action)
	require.Equal(t, "switch_limit", second.Reason)

	stop := NewOpenAIRequestFilteredFailure(NextProviderStop)
	require.False(t, stop.ShouldRetryNextProvider())
	require.False(t, stop.RetryFailure().RetryNext)
}

func TestOpenAIRequestFilteredContext(t *testing.T) {
	_, ok := OpenAIRequestFilteredFromContext(context.Background())
	require.False(t, ok)
	want := OpenAIRequestFilteredContext{Hosts: []string{"a.example", "b.example"}, SourceHost: "a.example", Alternate: true}
	got, ok := OpenAIRequestFilteredFromContext(WithOpenAIRequestFiltered(context.Background(), want))
	require.True(t, ok)
	require.Equal(t, want, got)
}
