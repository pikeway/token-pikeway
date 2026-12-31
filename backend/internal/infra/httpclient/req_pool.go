package httpclient

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/imroc/req/v3"

	proxyurl "github.com/TokenFlux/TokenRouter/internal/infra/httpclient/proxy"
	servertiming "github.com/TokenFlux/TokenRouter/internal/infra/telemetry/timing"
)

// req_pool.go caches configured req clients and instruments their HTTP
// requests for dependency timing.
// req clients share connections only when their supplied proxy text, overall
// timeout, browser impersonation profile, and force-HTTP/2 flag identify the
// same cache key. Proxy syntax is checked during construction, while the key
// uses trimmed input before SOCKS scheme normalization, so equivalent
// normalized proxies can still have separate entries.
//
// Each impersonation profile pairs its own TLS, HTTP/2, and User-Agent identity
// from req: Chrome keeps claude.ai authorization unchanged, while Firefox serves
// chatgpt.com privacy exchanges whose Cloudflare challenges req's Chrome/120
// fingerprint. Concurrent misses may build several candidates. LoadOrStore
// chooses a shared client when the stored value has the expected type; an
// unexpected existing value stays stored and the new candidate is returned
// directly. Callers treat returned client configuration as immutable, and
// transport instrumentation is installed during construction before the client
// can be published.

const (
	ImpersonationNone    ImpersonationProfile = ""        // no browser impersonation
	ImpersonationChrome  ImpersonationProfile = "chrome"  // req ImpersonateChrome TLS, HTTP/2, and UA profile
	ImpersonationFirefox ImpersonationProfile = "firefox" // req ImpersonateFirefox TLS, HTTP/2, and UA profile
)

// sharedReqClients caches req clients by construction options.
//
// Clients share their underlying connection pools.
// The key includes proxy, timeout, impersonation, and HTTP/2 settings.
// Concurrent misses may construct multiple candidates.
// LoadOrStore selects the shared instance returned to callers.
var sharedReqClients sync.Map

// ImpersonationProfile selects the matching TLS, HTTP/2, and User-Agent browser
// fingerprint applied to a shared req client.
type ImpersonationProfile string

// ReqClientOptions selects cache identity and construction settings for shared req clients.
type ReqClientOptions struct {
	ProxyURL      string               // HTTP, HTTPS, SOCKS5, or SOCKS5H proxy URL
	Timeout       time.Duration        // Overall request timeout
	Impersonation ImpersonationProfile // browser fingerprint profile; ImpersonationNone disables it
	ForceHTTP2    bool                 // enable forced HTTP/2 negotiation
}

// GetSharedReqClient returns a req client keyed by the supplied construction
// options. Callers keep its configuration immutable after publication,
// because requests can share its transport and connection pool. Invalid proxy
// syntax or an unsupported impersonation profile stops construction.
//
// Concurrent cache misses can construct separate candidates before
// LoadOrStore selects one stored client. If an unexpected value already
// occupies the key, that value remains in the cache and this caller receives
// its new candidate. Timing instrumentation is attached before either return
// path.
//
// @project-doc docs/operations/upstream_transport_security.md#upstream_client_pool
func GetSharedReqClient(opts ReqClientOptions) (*req.Client, error) {
	key := buildReqClientKey(opts)
	if cached, ok := sharedReqClients.Load(key); ok {
		if c, ok := cached.(*req.Client); ok {
			return c, nil
		}
	}

	client := req.C().SetTimeout(opts.Timeout).SetCookieJar(nil)
	if opts.ForceHTTP2 {
		client = client.EnableForceHTTP2()
	}
	switch opts.Impersonation {
	case ImpersonationNone:
	case ImpersonationChrome:
		client = client.ImpersonateChrome()
	case ImpersonationFirefox:
		client = client.ImpersonateFirefox()
	default:
		return nil, fmt.Errorf("unsupported browser impersonation profile %q", opts.Impersonation)
	}
	trimmed, _, err := proxyurl.Parse(opts.ProxyURL)
	if err != nil {
		return nil, err
	}
	if trimmed != "" {
		client.SetProxyURL(trimmed)
	}
	client = InstrumentReqClient(client)

	// Publish only after construction and instrumentation. LoadOrStore selects
	// a competing client when usable; an unexpected cached type remains stored.
	actual, _ := sharedReqClients.LoadOrStore(key, client)
	if c, ok := actual.(*req.Client); ok {
		return c, nil
	}
	return client, nil
}

// InstrumentReqClient adds request-context dependency timing to client's
// transport and returns the same pointer. Nil input returns nil; call before
// concurrent use, since registration mutates the transport and repeated calls
// add another wrapper.
func InstrumentReqClient(client *req.Client) *req.Client {
	if client == nil {
		return nil
	}
	client.GetTransport().WrapRoundTripFunc(func(rt http.RoundTripper) req.HttpRoundTripFunc {
		timed := servertiming.WrapRoundTripper(rt)
		return timed.RoundTrip
	})
	return client
}

// buildReqClientKey returns trimmed supplied proxy text, timeout, impersonation
// profile, and HTTP/2 flag as one cache identity. It does not normalize URL
// schemes, so normalized routing equivalence alone does not establish client reuse.
func buildReqClientKey(opts ReqClientOptions) string {
	return fmt.Sprintf("%s|%s|%s|%t",
		strings.TrimSpace(opts.ProxyURL),
		opts.Timeout.String(),
		opts.Impersonation,
		opts.ForceHTTP2,
	)
}
