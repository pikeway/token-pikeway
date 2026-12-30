package openai

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_ws_write_context_test.go verifies cancellation during a write and value release afterwards.

func TestPikewayWSWriteContextRelease(t *testing.T) {
	type keyType struct{}
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), keyType{}, "retained"))
	wrapper := &pikewayWSWriteContext{}
	wrapper.request.Store(&ctx)
	require.Equal(t, "retained", wrapper.Value(keyType{}))
	cancel()
	require.ErrorIs(t, wrapper.Err(), context.Canceled)
	wrapper.request.Store(nil)
	require.Nil(t, wrapper.Value(keyType{}))
	require.Nil(t, wrapper.Done())
	require.NoError(t, wrapper.Err())
	_, deadline := wrapper.Deadline()
	require.False(t, deadline)
}
