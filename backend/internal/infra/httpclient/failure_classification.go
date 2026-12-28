package httpclient

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"
	"time"
)

// failure_classification.go classifies transport errors for callers deciding
// whether a provider failure is persistent.
// Transport errors can provide wrapped errno or DNS details, or only a
// proxy's diagnostic text. Classification gives routing callers a
// persistent-failure indication from those available signals; callers apply
// their own provider removal and retry policy.

// Suggested pauses for a provider after a persistent failure. A network that is
// unreachable usually returns soon, while rejected proxy credentials need an
// administrator.
const (
	ReachabilityCooldown = 30 * time.Second
	ProxyAuthCooldown    = 10 * time.Minute
)

// TransportFailure classifies technical failures; callers decide provider removal and retries.
type TransportFailure struct {
	// Persistent identifies a recognized connection, DNS, or proxy-authentication
	// failure; routing callers still decide whether to remove or retry providers.
	Persistent bool
	// ProxyAuth marks rejected proxy credentials: a local fault that does not
	// recover on its own, unlike an unreachable network.
	ProxyAuth bool
	// Cooldown is the suggested provider pause for a persistent failure.
	Cooldown time.Duration
}

const (
	reachabilityCooldown = 30 * time.Second
	proxyAuthCooldown    = 10 * time.Minute
)

// ClassifyTransportFailure reports whether err matches refused or unreachable
// connections, missing DNS names, or selected proxy-authentication text. Nil
// and unrecognized errors return an unset classification; string markers are
// matched case-insensitively after typed checks.
func ClassifyTransportFailure(err error) TransportFailure {
	if err == nil {
		return TransportFailure{}
	}
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) {
		return TransportFailure{Persistent: true, Cooldown: ReachabilityCooldown}
	}
	var dnsError *net.DNSError
	if errors.As(err, &dnsError) && dnsError.IsNotFound {
		return TransportFailure{Persistent: true, Cooldown: ReachabilityCooldown}
	}
	// Proxy wrappers may expose diagnostic text without an errno or DNS type.
	// Recognize the selected failure messages after typed classification has missed.
	message := strings.ToLower(err.Error())
	for _, marker := range []string{"authentication failed", "proxy authentication required"} {
		if strings.Contains(message, marker) {
			return TransportFailure{Persistent: true, ProxyAuth: true, Cooldown: ProxyAuthCooldown}
		}
	}
	for _, marker := range []string{"connection refused", "no route to host", "network is unreachable", "no such host"} {
		if strings.Contains(message, marker) {
			return TransportFailure{Persistent: true, Cooldown: ReachabilityCooldown}
		}
	}
	return TransportFailure{}
}

// ConnectionReset reports whether err ended an established connection or one
// of its HTTP/2 streams. Dial, proxy, timeout and cancellation failures return
// false: replaying them cannot recover a request lost with a shared connection.
func ConnectionReset(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return false
	}
	if opErr, ok := errors.AsType[*net.OpError](err); ok && (opErr.Op == "dial" || opErr.Op == "proxyconnect") {
		return false
	}
	for _, reset := range []error{syscall.ECONNRESET, syscall.ECONNABORTED, syscall.EPIPE, io.ErrUnexpectedEOF, io.EOF} {
		if errors.Is(err, reset) {
			return true
		}
	}
	// net/http keeps its HTTP/2 errors unexported, so only their text is left.
	message := strings.ToLower(err.Error())
	for _, marker := range []string{
		"connection refused", "no route to host", "network is unreachable", "no such host",
		"dial tcp", "proxyconnect", "timeout", "deadline exceeded", "context canceled",
	} {
		if strings.Contains(message, marker) {
			return false
		}
	}
	for _, marker := range []string{
		"connection reset by peer", "connection was forcibly closed", "unexpected eof", "broken pipe",
		"http2: client connection lost", "server sent goaway", "stream error: stream id",
	} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}
