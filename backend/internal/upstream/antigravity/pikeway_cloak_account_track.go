package antigravity

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
)

// pikeway_cloak_account_track.go implements the CLIProxyAPI X-Aicode-Account-Track
// rules from refused commits 76f546d37f, e87fbc62e2, and the request-header part
// of 2ce2c934ca. Unified OAuth credentials declare consumer or business account
// tracks on trusted Google Cloud Code v1internal requests, on initial requests
// matching an administrator-configured Cloud Code origin (HTTPS or loopback HTTP),
// and on onboarding/LRO requests against a validated discovered base URL. Redirect
// targets only inherit the header on trusted Google Cloud Code targets; custom
// origins and admin proxies are never trusted as redirect destinations.

const (
	// AccountTrackHeader is the HTTP header declaring the Antigravity account track.
	AccountTrackHeader = "X-Aicode-Account-Track"
	// AccountTrackConsumer declares a consumer Unified OAuth account.
	AccountTrackConsumer = "consumer"
	// AccountTrackBusiness declares a business or workspace Unified OAuth account.
	AccountTrackBusiness = "business"
)

// IsUnifiedOAuthMetadata reports whether credential metadata belongs to a Unified
// OAuth token issued by the configured Unified client ID or marked Unified, matching the upstream metadata keys
// oauth_client (unified, enterprise, gcp versus consumer, legacy), unified bool,
// and client_id in that precedence order.
func IsUnifiedOAuthMetadata(metadata map[string]any) bool {
	if len(metadata) == 0 {
		return false
	}
	if raw, ok := metadata["oauth_client"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "unified", "enterprise", "gcp":
			return true
		case AccountTrackConsumer, "legacy":
			return false
		}
	}
	if unified, ok := metadata["unified"].(bool); ok && unified {
		return true
	}
	if cid, ok := metadata["client_id"].(string); ok && UnifiedClientID != "" && strings.TrimSpace(cid) != "" && strings.TrimSpace(cid) == UnifiedClientID {
		return true
	}
	return false
}

// AccountTrackForMetadata returns "consumer" or "business" for Unified OAuth
// credentials, honoring an explicit account_track metadata override and falling
// back to "consumer". Legacy Consumer credentials return the empty string so the
// header is omitted.
func AccountTrackForMetadata(metadata map[string]any) string {
	if !IsUnifiedOAuthMetadata(metadata) {
		return ""
	}
	if raw, ok := metadata["account_track"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case AccountTrackConsumer:
			return AccountTrackConsumer
		case AccountTrackBusiness:
			return AccountTrackBusiness
		}
	}
	return AccountTrackConsumer
}

// IsTrustedCloudCodeTarget reports whether the connection target URL and any Host
// override both target Google Cloud Code over HTTPS on a clean /v1internal RPC or
// operation path.
func IsTrustedCloudCodeTarget(target *url.URL, hostOverride string) bool {
	if target == nil || !strings.EqualFold(target.Scheme, "https") || target.Opaque != "" ||
		!trustedCloudCodeAuthority(target.Host) || (hostOverride != "" && hostOverride != target.Host && !trustedCloudCodeAuthority(hostOverride)) {
		return false
	}
	return cloudCodeV1InternalPath(target)
}

// ApplyAccountTrack sets track on req only when the track is consumer or business,
// no explicit AccountTrackHeader is already set, and the destination is a trusted
// Google Cloud Code v1internal target. It reports whether it added the header.
func ApplyAccountTrack(req *http.Request, track string) bool {
	return ApplyAccountTrackForEndpoint(req, track, "")
}

// ApplyAccountTrackForEndpoint also permits an exact validated trustedOrigin
// (scheme://host, matched case-insensitively including explicit port) on the
// initial request. trustedOrigin must come from an administrator endpoint
// configuration or validated onboarding discovery, never from req itself or a
// redirect. Non-Google origins must still be HTTPS or loopback HTTP, keep cloud
// v1internal paths, and match any req.Host override. Callers following redirects
// must compose AccountTrackRedirectPolicy because custom origins are stripped on
// every redirect hop.
func ApplyAccountTrackForEndpoint(req *http.Request, track, trustedOrigin string) bool {
	track = strings.TrimSpace(track)
	if (track != AccountTrackConsumer && track != AccountTrackBusiness) || req == nil ||
		req.URL == nil || req.Header.Get(AccountTrackHeader) != "" {
		return false
	}
	if !IsTrustedCloudCodeTarget(req.URL, req.Host) {
		target := req.URL
		if trustedOrigin == "" || target.User != nil || target.Opaque != "" ||
			(!strings.EqualFold(target.Scheme, "https") && !isLoopbackOriginHost(target.Hostname())) ||
			!strings.EqualFold(target.Scheme+"://"+target.Host, trustedOrigin) ||
			(req.Host != "" && !strings.EqualFold(req.Host, target.Host)) || !cloudCodeV1InternalPath(target) {
			return false
		}
	}
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	req.Header.Set(AccountTrackHeader, track)
	return true
}

// AccountTrackRedirectPolicy wraps previous (or applies the default ten-redirect
// limit when previous is nil) and strips X-Aicode-Account-Track whenever a redirect
// destination is not a trusted Google Cloud Code v1internal target. The strip runs
// before previous and again after previous so a Host or URL rewrite by previous
// cannot leak the header. Errors from previous, including http.ErrUseLastResponse
// from egress redirect policies, are returned unchanged.
func AccountTrackRedirectPolicy(previous func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		stripUntrustedAccountTrack(req)
		if previous != nil {
			if err := previous(req, via); err != nil {
				return err
			}
			stripUntrustedAccountTrack(req)
			return nil
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
}

// AntigravityNoRedirectPolicy rejects automatic redirect following with
// http.ErrUseLastResponse for onboarding and account probe clients that require
// endpoint switching in caller code rather than HTTP redirects.
func AntigravityNoRedirectPolicy(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// ValidateAntigravityDynamicBaseURL validates a discovered onboarding base URL
// and returns its canonical https://host origin (lowercase hostname, explicit
// default :443 and trailing slashes removed). Only HTTPS origins on well-formed
// *.googleapis.com names with no userinfo, IP literal, path, query, or fragment are
// accepted; non-443 ports are rejected.
func ValidateAntigravityDynamicBaseURL(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n?#") {
		return "", false
	}
	trimmed = strings.TrimRight(trimmed, "/")
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed == nil {
		return "", false
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return "", false
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.RawFragment != "" {
		return "", false
	}
	if parsed.Path != "" || parsed.RawPath != "" || parsed.Opaque != "" {
		return "", false
	}
	if parsed.Host == "" {
		return "", false
	}
	if strings.Contains(parsed.Host, ":") {
		splitHost, port, errSplit := net.SplitHostPort(parsed.Host)
		if errSplit != nil || splitHost == "" || port != "443" {
			return "", false
		}
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" || !isValidGoogleAPIsDNSName(host) {
		return "", false
	}
	return "https://" + host, true
}

// AntigravityOnboardingBaseURLs orders onboarding base URLs from a discovered
// dynamic endpoint followed by the production daily endpoint fallback. Invalid
// or duplicate daily endpoints yield only the daily endpoint.
func AntigravityOnboardingBaseURLs(discoveredEndpoint string) []string {
	daily := antigravityDailyBaseURL
	if normalized, ok := ValidateAntigravityDynamicBaseURL(discoveredEndpoint); ok && normalized != daily {
		return []string{normalized, daily}
	}
	return []string{daily}
}

// NormalizeAntigravityAdminOrigin validates an administrator-configured Cloud Code
// base URL and returns the normalized origin (scheme://host[:port]) for use as
// trustedOrigin in ApplyAccountTrackForEndpoint. Plain HTTP is accepted only for
// loopback addresses or localhost. Non-root paths, queries, fragments, userinfo,
// and Google AICode hosts are rejected with the empty string.
func NormalizeAntigravityAdminOrigin(raw string) string {
	if strings.ContainsAny(raw, "\r\n\t") {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return ""
	}
	if u.Scheme != "https" {
		host := u.Hostname()
		addr, errAddr := netip.ParseAddr(host)
		isLoopback := (errAddr == nil && addr.Unmap().IsLoopback()) || strings.EqualFold(host, "localhost")
		if u.Scheme != "http" || !isLoopback {
			return ""
		}
	}
	if isGoogleAICodeHostname(u.Hostname()) {
		return ""
	}
	return strings.TrimRight(u.String(), "/")
}

func stripUntrustedAccountTrack(req *http.Request) {
	if req != nil && !IsTrustedCloudCodeTarget(req.URL, req.Host) {
		req.Header.Del(AccountTrackHeader)
	}
}

func cloudCodeV1InternalPath(target *url.URL) bool {
	p := target.EscapedPath()
	return (p == "/v1internal" || strings.HasPrefix(p, "/v1internal:") || strings.HasPrefix(p, "/v1internal/")) &&
		path.Clean(target.Path) == strings.TrimSuffix(target.Path, "/")
}

func trustedCloudCodeAuthority(authority string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(authority, ":443"), "."))
	for _, c := range h {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '.' {
			return false
		}
	}
	return h == "cloudcode-pa.googleapis.com" ||
		strings.HasSuffix(h, "-cloudcode-pa.googleapis.com") ||
		strings.HasSuffix(h, ".cloudcode-pa.googleapis.com") ||
		strings.HasSuffix(h, "-cloudcode-pa.sandbox.googleapis.com") ||
		strings.HasSuffix(h, ".cloudcode-pa.sandbox.googleapis.com")
}

func isLoopbackOriginHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}

func isValidGoogleAPIsDNSName(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	if _, errIP := netip.ParseAddr(host); errIP == nil || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") {
		return false
	}
	if host != "googleapis.com" && !strings.HasSuffix(host, ".googleapis.com") {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := range len(label) {
			ch := label[i]
			if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '-' {
				return false
			}
		}
	}
	return true
}

func isGoogleAICodeHostname(hostname string) bool {
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(hostname), "."))
	switch host {
	case "aicode.googleapis.com", "businessaicode.googleapis.com", "preprod-aicode.sandbox.googleapis.com":
		return true
	}
	return strings.HasSuffix(host, "-aicode.sandbox.googleapis.com") ||
		strings.HasSuffix(host, ".aicode.googleapis.com") ||
		strings.HasSuffix(host, "-businessaicode.sandbox.googleapis.com") ||
		strings.HasSuffix(host, ".businessaicode.googleapis.com")
}
