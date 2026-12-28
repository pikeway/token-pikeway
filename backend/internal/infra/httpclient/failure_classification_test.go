package httpclient

import (
	"errors"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestClassifyTransportFailureCooldown checks that an unreachable network gets
// the short pause and rejected proxy credentials the long one.
func TestClassifyTransportFailureCooldown(t *testing.T) {
	for _, tc := range []struct {
		err  error         // transport failure
		want time.Duration // suggested pause, zero for a transient failure
	}{
		{syscall.ECONNREFUSED, ReachabilityCooldown},
		{errors.New("dial tcp: lookup proxy.invalid: no such host"), ReachabilityCooldown},
		{errors.New("socks connect: username/password authentication failed"), ProxyAuthCooldown},
		{errors.New("read: connection reset by peer"), 0},
	} {
		failure := ClassifyTransportFailure(tc.err)
		require.Equal(t, tc.want, failure.Cooldown, tc.err.Error())
		require.Equal(t, tc.want > 0, failure.Persistent, tc.err.Error())
	}
}
