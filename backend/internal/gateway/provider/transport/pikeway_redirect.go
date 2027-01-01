package transport

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// pikeway_redirect.go is a Pikeway addition: it keeps provider credentials and
// prompts from following a redirect to another site. net/http removes only
// Authorization and Cookie when the host changes, while many upstreams read the
// key from x-api-key or the query, and a 307 or 308 repeats the whole body.

// maxRedirects is the limit of net/http, which an own check replaces.
const maxRedirects = 10

// errCredentialRedirect ends such a request. Following it without the key would
// end in a 401 that disables a working provider.
var errCredentialRedirect = errors.New("upstream redirected a request with credentials to another site")

// pikewayGuardRedirects returns a copy of client that follows a request with
// credentials only within the site it was sent to. Requests without credentials,
// such as downloads of generated files, keep the client's own rules.
func pikewayGuardRedirects(client *http.Client) *http.Client {
	previous := client.CheckRedirect
	guarded := *client
	guarded.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) > 0 && carriesCredentials(via[0]) && !sameSite(via[0].URL, next.URL) {
			return errCredentialRedirect
		}
		if previous != nil {
			return previous(next, via)
		}
		if len(via) >= maxRedirects {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &guarded
}

// sameSite allows the same host, a subdomain of it, as net/http does for
// Authorization, and an upgrade to HTTPS, but never a downgrade.
func sameSite(from, to *url.URL) bool {
	if from == nil || to == nil || strings.EqualFold(from.Scheme, "https") && !strings.EqualFold(to.Scheme, "https") {
		return false
	}
	source, target := strings.ToLower(from.Hostname()), strings.ToLower(to.Hostname())
	return source != "" && (source == target || strings.HasSuffix(target, "."+source))
}

// carriesCredentials recognizes a credential by the name of its header or query
// parameter, because providers and header overrides use many names.
func carriesCredentials(req *http.Request) bool {
	if req.URL != nil && req.URL.User != nil {
		return true
	}
	for name := range req.Header {
		if credentialName(name) {
			return true
		}
	}
	if req.URL != nil {
		for name := range req.URL.Query() {
			if credentialName(name) {
				return true
			}
		}
	}
	return false
}

func credentialName(name string) bool {
	name = strings.ToLower(name)
	for _, part := range []string{"auth", "key", "token", "secret", "cookie", "credential", "signature"} {
		if strings.Contains(name, part) {
			return true
		}
	}
	return false
}
