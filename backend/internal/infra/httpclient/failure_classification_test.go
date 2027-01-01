package httpclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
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

// TestConnectionReset separates a lost established connection from failures
// that a replay would only repeat.
func TestConnectionReset(t *testing.T) {
	for _, err := range []error{
		&net.OpError{Op: "read", Err: syscall.ECONNRESET},
		&url.Error{Op: "Post", URL: "https://fixture.invalid", Err: io.EOF},
		fmt.Errorf("read: %w", io.ErrUnexpectedEOF),
		errors.New("http2: client connection lost"),
		errors.New("http2: client connection force closed via ClientConn.Close"),
		errors.New("http2: client conn is closed"),
		errors.New("http2: server sent GOAWAY and closed the connection"),
		errors.New("stream error: stream ID 7; INTERNAL_ERROR; received from peer"),
	} {
		require.True(t, ConnectionReset(err), err.Error())
	}
	for _, err := range []error{
		nil,
		context.Canceled,
		fmt.Errorf("read: %w", context.DeadlineExceeded),
		&net.OpError{Op: "dial", Err: syscall.ECONNRESET},
		&net.OpError{Op: "proxyconnect", Err: io.EOF},
		&net.OpError{Op: "read", Err: syscall.ETIMEDOUT},
		errors.New("proxyconnect tcp: connection reset by peer"),
		errors.New("tls: bad certificate"),
	} {
		require.False(t, ConnectionReset(err), "%v", err)
	}
}
