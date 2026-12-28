//go:build linux

package proxy

import (
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestNewNetworkDialerBoundsDeadConnections dials a loopback listener and reads
// the applied socket options, which together end a silent connection after
// thirty seconds.
func TestNewNetworkDialerBoundsDeadConnections(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()
	dialer := NewNetworkDialer()
	require.Equal(t, 10*time.Second, dialer.Timeout)
	conn, err := dialer.DialContext(t.Context(), "tcp", listener.Addr().String())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	tcp, ok := conn.(*net.TCPConn)
	require.True(t, ok)
	raw, err := tcp.SyscallConn()
	require.NoError(t, err)
	option := func(level, name int) int {
		value := 0
		var optionErr error
		require.NoError(t, raw.Control(func(fd uintptr) { value, optionErr = syscall.GetsockoptInt(int(fd), level, name) }))
		require.NoError(t, optionErr)
		return value
	}
	require.Equal(t, 1, option(syscall.SOL_SOCKET, syscall.SO_KEEPALIVE))
	require.Equal(t, 15, option(syscall.IPPROTO_TCP, syscall.TCP_KEEPIDLE))
	require.Equal(t, 5, option(syscall.IPPROTO_TCP, syscall.TCP_KEEPINTVL))
	require.Equal(t, 3, option(syscall.IPPROTO_TCP, syscall.TCP_KEEPCNT))
	require.Equal(t, 30000, option(syscall.IPPROTO_TCP, tcpUserTimeoutLinuxID))
}
