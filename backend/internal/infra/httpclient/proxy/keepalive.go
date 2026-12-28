package proxy

import (
	"net"
	"time"
)

// keepalive.go builds the TCP dialer shared by direct, proxied and fingerprint
// upstream connections.
// A peer that stops answering is given up about thirty seconds after its last
// packet: fifteen idle seconds, then three probes five seconds apart. Go's
// defaults for the interval and count would take almost three minutes.

// Upstream TCP limits. tcpUserTimeout equals idle plus interval times count:
// once set, the kernel aborts on it rather than on the probe count. It also
// bounds request data that the peer never acknowledges, where keepalive probes
// do not run.
const (
	networkDialTimeout    = 10 * time.Second
	keepAliveIdle         = 15 * time.Second
	keepAliveInterval     = 5 * time.Second
	keepAliveCount        = 3
	tcpUserTimeout        = keepAliveIdle + keepAliveInterval*keepAliveCount
	tcpUserTimeoutLinuxID = 0x12 // TCP_USER_TIMEOUT, absent from package syscall on some platforms
)

// NewNetworkDialer returns a dialer that bounds connection setup to ten seconds
// and detects dead established connections in about thirty.
func NewNetworkDialer() *net.Dialer {
	return &net.Dialer{
		Timeout: networkDialTimeout,
		KeepAliveConfig: net.KeepAliveConfig{
			Enable:   true,
			Idle:     keepAliveIdle,
			Interval: keepAliveInterval,
			Count:    keepAliveCount,
		},
		Control: setTCPUserTimeout,
	}
}
