package grok

import (
	"net/http"
	"runtime"
	"strings"
)

// cli_identity.go selects Grok CLI versions and applies client identity
// headers to forwarding requests.
// Grok CLI proxy requests advertise the official interactive pager/shell
// identity captured from the normal CLI interface. The configuration override
// is accepted only as canonical SemVer meeting the pinned minimum; other values
// select the bundled version. Proxy-specific headers apply by hostname, while
// runtime helpers can apply client identity to other forwarding requests.

// These constants identify Grok Build requests to the CLI chat proxy.
// Versions are bundled with the binary; explicit configuration can select a supported override.
const (
	// CLIProxyHost selects the target for proxy-specific client identity headers.
	CLIProxyHost = "cli-chat-proxy.grok.com"

	// CLIStableVersion aliases the minimum accepted by both builders and transport.
	CLIStableVersion = CLIClientVersion

	// CLITokenAuth supplies the proxy's fixed CLI token identity header value.
	CLITokenAuth = "xai-grok-cli"

	// CLIClientIdentifier is the x-grok-client-identifier value for Grok CLI requests.
	CLIClientIdentifier = "grok-pager"

	// CLIClientMode aligns Grok CLI requests with the official interactive client mode.
	CLIClientMode = "interactive"

	cliAuthenticateResponse = "authenticate-response"
)

// ResolveCLIVersion returns the trimmed configuration override when it passes
// IsSupportedCLIVersion. Blank, invalid, noncanonical, or too-old values
// select CLIClientVersion, keeping the advertised version within the accepted
// local version rule.
func ResolveCLIVersion() string {
	version := strings.TrimSpace(currentOverrides().CLIVersion)
	if !IsSupportedCLIVersion(version) {
		return CLIClientVersion
	}
	return version
}

// IsSupportedCLIVersion reports whether the supplied version is canonical
// SemVer accepted by the transport at or above CLIClientVersion. Supply text without the v prefix or
// surrounding whitespace; prerelease ordering follows the semver comparison.
// Build metadata is rejected because semver.Canonical removes it, making the
// canonical result differ from the supplied version.
func IsSupportedCLIVersion(version string) bool {
	return IsTransportCLIVersionSupported(version) // Pikeway: builders and dispatch share one accepted-version contract.
}

// CLIUserAgent formats the official interactive CLI User-Agent using the
// supplied version and Rust platform/architecture names. Blank trimmed text
// selects CLIClientVersion, while nonblank input is used as supplied. Call
// ResolveCLIVersion first when input needs version validation.
func CLIUserAgent(version string) string {
	if strings.TrimSpace(version) == "" {
		version = CLIClientVersion
	}
	platform, arch := runtime.GOOS, runtime.GOARCH
	if platform == "darwin" {
		platform = "macos"
	}
	switch arch {
	case "amd64":
		arch = "x86_64"
	case "arm64":
		arch = "aarch64"
	case "386":
		arch = "x86"
	}
	return "grok-pager/" + version + " grok-shell/" + version + " (" + platform + "; " + arch + ")"
}

// ApplyCLIProxyHeaders replaces client identity headers for CLIProxyHost. Nil
// requests, missing URLs, and other hostnames are ignored. Matching requests
// receive an allocated Header map when needed and the current resolved
// version regardless of their existing identity headers.
func ApplyCLIProxyHeaders(req *http.Request) {
	if req == nil || req.URL == nil || !strings.EqualFold(strings.TrimSpace(req.URL.Hostname()), CLIProxyHost) {
		return
	}
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	applyCLIProxyIdentityHeaders(req.Header, ResolveCLIVersion())
}

// DefaultGrokUpstreamUserAgent returns the interactive CLI User-Agent built
// from the currently resolved Grok CLI version.
func DefaultGrokUpstreamUserAgent() string {
	return CLIUserAgent(ResolveCLIVersion())
}

// applyCLIProxyIdentityHeaders stamps the complete proxy-host identity matrix
// shared by model probes and final transport dispatch.
// @project-doc docs/interfaces/grok_upstream.md#grok_cli_identity
func applyCLIProxyIdentityHeaders(headers http.Header, version string) {
	headers.Set("X-XAI-Token-Auth", CLITokenAuth)
	headers.Set("x-grok-client-version", version)
	headers.Set("x-grok-client-identifier", CLIClientIdentifier)
	headers.Set("x-grok-client-mode", CLIClientMode)
	headers.Set("x-authenticateresponse", cliAuthenticateResponse)
	headers.Set("User-Agent", CLIUserAgent(version))
}
