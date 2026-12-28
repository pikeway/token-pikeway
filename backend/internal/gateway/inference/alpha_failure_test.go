package inference

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAlphaFailure(t *testing.T) {
	require.False(t, AlphaProviderErrorSideEffects(401, false))
	require.False(t, AlphaProviderErrorSideEffects(404, false))
	require.True(t, AlphaProviderErrorSideEffects(429, false))
	require.False(t, AlphaProviderErrorSideEffects(403, false))
	require.True(t, AlphaProviderErrorSideEffects(403, true))
	require.True(t, AlphaEndpointUnsupported(true, 405))
	require.False(t, AlphaEndpointUnsupported(false, 405))
}
