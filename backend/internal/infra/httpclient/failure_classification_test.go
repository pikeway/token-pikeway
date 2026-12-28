package httpclient

import (
	"errors"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestClassifyTransportFailureCooldown checks that an unreachable host is avoided
// only briefly, while rejected proxy credentials keep the long pause.
func TestClassifyTransportFailureCooldown(t *testing.T) {
	require.Equal(t, 30*time.Second, ClassifyTransportFailure(syscall.ECONNREFUSED).Cooldown)
	require.Equal(t, 30*time.Second, ClassifyTransportFailure(errors.New("lookup proxy: no such host")).Cooldown)
	require.Equal(t, 10*time.Minute, ClassifyTransportFailure(errors.New("Proxy Authentication Required")).Cooldown)
	require.Zero(t, ClassifyTransportFailure(errors.New("unexpected EOF")).Cooldown)
}
