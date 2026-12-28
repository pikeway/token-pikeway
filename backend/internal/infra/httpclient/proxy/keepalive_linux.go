package proxy

import (
	"log/slog"
	"syscall"
)

// keepalive_linux.go sets the Linux limit for unacknowledged TCP data.

// setTCPUserTimeout applies tcpUserTimeout to a socket before it connects. A
// refusal is logged and the dial continues with keepalive alone, as the
// standard library does for its own keepalive options.
func setTCPUserTimeout(network, _ string, raw syscall.RawConn) error {
	var optionErr error
	if err := raw.Control(func(fd uintptr) {
		optionErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpUserTimeoutLinuxID, int(tcpUserTimeout.Milliseconds()))
	}); err != nil {
		optionErr = err
	}
	if optionErr != nil {
		slog.Warn("upstream_tcp_user_timeout_not_set", "network", network, "error", optionErr)
	}
	return nil
}
