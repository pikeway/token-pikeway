package provider

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
	"github.com/TokenFlux/TokenRouter/internal/upstream/antigravity"
)

// antigravity_account_track.go wires Unified Account-Track origin resolution and
// per-hop redirect stripping into Antigravity dispatch without changing shared
// transport or egress policy. Requests without an Account-Track header, or with
// DisableRedirects already marked, use the underlying Do callback unchanged.
// Header-carrying requests follow redirects hop by hop: each hop dispatches with
// redirects disabled at the transport (which still validates request hosts under
// global and PublicHostsOnly policy) and passes the next hop through
// AccountTrackRedirectPolicy before sending.

const antigravityRedirectDrainBytes = 4 << 10 // bounded drain before closing a redirect response body

// antigravityAccountTrackAdminOrigin resolves an administrator-configured custom
// base URL override (base_url credential or Extra) into a normalized trusted
// origin. Blank or invalid overrides return empty so built-in Google trust rules
// apply on their own.
func antigravityAccountTrackAdminOrigin(value *provider.Record) string {
	if value == nil {
		return ""
	}
	raw := strings.TrimSpace(value.GetCredential("base_url"))
	if raw == "" {
		raw = strings.TrimSpace(value.GetExtraString("base_url"))
	}
	if raw == "" {
		return ""
	}
	return antigravity.NormalizeAntigravityAdminOrigin(raw)
}

// antigravitySendWithAccountTrackRedirects dispatches req through do. When req
// carries AccountTrackHeader and redirects are not disabled by context policy,
// each hop is dispatched with transport redirects suppressed and the next hop is
// approved by AccountTrackRedirectPolicy before it is sent. A policy returning
// http.ErrUseLastResponse yields the open last response, matching http.Client;
// other policy errors close the redirect body and return the error unchanged.
// @project-doc docs/interfaces/antigravity_upstream.md#antigravity_account_contract
func antigravitySendWithAccountTrackRedirects(do func(*http.Request) (*http.Response, error), req *http.Request) (*http.Response, error) {
	if req == nil || req.Header.Get(antigravity.AccountTrackHeader) == "" || upstream.HTTPUpstreamRedirectsDisabled(req.Context()) {
		return do(req)
	}

	policy := antigravity.AccountTrackRedirectPolicy(nil)
	current := req
	var via []*http.Request
	for {
		hopReq := current.WithContext(upstream.WithHTTPUpstreamRedirectsDisabled(current.Context()))
		resp, err := do(hopReq)
		if err != nil || resp == nil || !isAntigravityRedirectStatus(resp.StatusCode) || resp.Header.Get("Location") == "" {
			return resp, err
		}

		nextURL, locErr := resp.Location()
		if locErr != nil {
			closeAntigravityRedirectBody(resp)
			return resp, &url.Error{Op: current.Method, URL: current.URL.String(), Err: locErr}
		}
		next, buildErr := nextAntigravityRedirectRequest(current, resp.StatusCode, nextURL)
		if buildErr != nil {
			closeAntigravityRedirectBody(resp)
			return resp, &url.Error{Op: current.Method, URL: current.URL.String(), Err: buildErr}
		}

		via = append(via, current)
		policyErr := policy(next, via)
		if policyErr != nil {
			if errors.Is(policyErr, http.ErrUseLastResponse) {
				return resp, nil
			}
			closeAntigravityRedirectBody(resp)
			return resp, policyErr
		}
		closeAntigravityRedirectBody(resp)
		current = next
	}
}

func isAntigravityRedirectStatus(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	default:
		return false
	}
}

func closeAntigravityRedirectBody(resp *http.Response) {
	if resp != nil && resp.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, antigravityRedirectDrainBytes))
		_ = resp.Body.Close()
	}
}

// nextAntigravityRedirectRequest builds the next hop request following standard
// HTTP method rewrite rules (303 and non-GET/HEAD 301/302 become GET without a
// body; 307/308 replay via GetBody), carries headers, and drops Host overrides and
// cross-domain Authorization/Cookie credentials.
func nextAntigravityRedirectRequest(prev *http.Request, status int, nextURL *url.URL) (*http.Request, error) {
	if nextURL == nil {
		return nil, errors.New("antigravity redirect location is nil")
	}
	method := prev.Method
	keepBody := true
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther:
		if method != http.MethodGet && method != http.MethodHead {
			method = http.MethodGet
			keepBody = false
		}
	}

	var body io.Reader
	if keepBody && prev.Body != nil {
		if prev.GetBody == nil {
			return nil, errors.New("antigravity redirect request body cannot be replayed")
		}
		replay, err := prev.GetBody()
		if err != nil {
			return nil, err
		}
		body = replay
	}

	next, err := http.NewRequestWithContext(prev.Context(), method, nextURL.String(), body)
	if err != nil {
		return nil, err
	}
	next.Header = prev.Header.Clone()
	if !keepBody {
		next.Header.Del("Content-Length")
		next.Header.Del("Content-Type")
	}
	if !strings.EqualFold(nextURL.Host, prev.URL.Host) {
		next.Host = ""
	}
	if !antigravityRedirectDomainMatch(nextURL.Hostname(), prev.URL.Hostname()) {
		next.Header.Del("Authorization")
		next.Header.Del("Cookie")
	}
	return next, nil
}

// antigravityRedirectDomainMatch reports whether dst matches or is a subdomain
// of src, mirroring net/http's sensitive-header forwarding rule.
func antigravityRedirectDomainMatch(dst, src string) bool {
	dst = strings.ToLower(strings.TrimSuffix(dst, "."))
	src = strings.ToLower(strings.TrimSuffix(src, "."))
	return dst == src || (src != "" && strings.HasSuffix(dst, "."+src))
}
