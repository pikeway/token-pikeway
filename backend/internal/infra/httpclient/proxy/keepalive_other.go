//go:build !linux

package proxy

import "syscall"

// keepalive_other.go leaves connections to keepalive probes on platforms
// without a user timeout socket option.

// setTCPUserTimeout is nil because the option exists on Linux only.
var setTCPUserTimeout func(network, address string, raw syscall.RawConn) error
