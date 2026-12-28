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

	"github.com/stretchr/testify/require"
)

// TestConnectionReset separates a lost established connection from failures
// that a replay would only repeat.
func TestConnectionReset(t *testing.T) {
	for _, err := range []error{
		&net.OpError{Op: "read", Err: syscall.ECONNRESET},
		&url.Error{Op: "Post", URL: "https://fixture.invalid", Err: io.EOF},
		fmt.Errorf("read: %w", io.ErrUnexpectedEOF),
		errors.New("http2: client connection lost"),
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
