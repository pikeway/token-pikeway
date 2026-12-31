package httpclient

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/imroc/req/v3"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient/tlsfingerprint"
	servertiming "github.com/TokenFlux/TokenRouter/internal/infra/telemetry/timing"
)

// req_pool_test.go verifies shared req client cache keys, impersonation profiles,
// wire User-Agent and sec-ch-ua headers, TLS ClientHello identity, and timing
// instrumentation.
// Shared req-client fixtures reset the package cache serially and inspect
// pointer reuse, option separation, and construction failures. An unexpected
// cache type remains stored while a fresh usable client is returned; local
// servers capture wire headers, TLS ClientHello records, and dependency timing.

// TestGetSharedReqClient_ForceHTTP2SeparatesCache constructs otherwise equal
// options with different HTTP/2 settings. It requires distinct clients and
// distinct cache keys so one negotiation choice does not reuse the other's
// entry.
func TestGetSharedReqClient_ForceHTTP2SeparatesCache(t *testing.T) {
	sharedReqClients = sync.Map{}
	base := ReqClientOptions{
		ProxyURL: "http://proxy.local:8080",
		Timeout:  time.Second,
	}
	clientDefault, err := GetSharedReqClient(base)
	require.NoError(t, err)

	force := base
	force.ForceHTTP2 = true
	clientForce, err := GetSharedReqClient(force)
	require.NoError(t, err)

	require.NotSame(t, clientDefault, clientForce)
	require.NotEqual(t, buildReqClientKey(base), buildReqClientKey(force))
}

// TestGetSharedReqClient_ReuseCachedClient requests the same construction
// options twice after clearing the cache. It requires the same client pointer
// on both calls, protecting reuse within that option identity.
func TestGetSharedReqClient_ReuseCachedClient(t *testing.T) {
	sharedReqClients = sync.Map{}
	opts := ReqClientOptions{
		ProxyURL: "http://proxy.local:8080",
		Timeout:  2 * time.Second,
	}
	first, err := GetSharedReqClient(opts)
	require.NoError(t, err)
	second, err := GetSharedReqClient(opts)
	require.NoError(t, err)
	require.Same(t, first, second)
}

// TestGetSharedReqClient_IgnoresNonClientCache seeds an unexpected value
// under the requested key. It requires a usable returned client while the
// stored value keeps its string type after LoadOrStore.
func TestGetSharedReqClient_IgnoresNonClientCache(t *testing.T) {
	sharedReqClients = sync.Map{}
	opts := ReqClientOptions{
		ProxyURL: " http://proxy.local:8080 ",
		Timeout:  3 * time.Second,
	}
	key := buildReqClientKey(opts)
	sharedReqClients.Store(key, "invalid")

	client, err := GetSharedReqClient(opts)
	require.NoError(t, err)

	require.NotNil(t, client)
	loaded, ok := sharedReqClients.Load(key)
	require.True(t, ok)
	require.IsType(t, "invalid", loaded)
}

// TestGetSharedReqClient_ImpersonateAndProxy supplies a spaced proxy URL with
// Chrome impersonation enabled. It requires successful construction and the
// exact trimmed proxy, timeout, and flag cache-key text.
func TestGetSharedReqClient_ImpersonateAndProxy(t *testing.T) {
	sharedReqClients = sync.Map{}
	opts := ReqClientOptions{
		ProxyURL:      "  http://proxy.local:8080  ",
		Timeout:       4 * time.Second,
		Impersonation: ImpersonationChrome,
	}
	client, err := GetSharedReqClient(opts)
	require.NoError(t, err)

	require.NotNil(t, client)
	require.Equal(t, "http://proxy.local:8080|4s|chrome|false", buildReqClientKey(opts))
}

// TestGetSharedReqClient_ImpersonateProfilesAreIsolated requires Chrome,
// Firefox, and non-impersonated options to use separate pool entries whose
// default User-Agent and Client Hints match each browser profile.
func TestGetSharedReqClient_ImpersonateProfilesAreIsolated(t *testing.T) {
	sharedReqClients = sync.Map{}
	base := ReqClientOptions{Timeout: 2 * time.Second}
	chromeOpts := base
	chromeOpts.Impersonation = ImpersonationChrome
	firefoxOpts := base
	firefoxOpts.Impersonation = ImpersonationFirefox

	chromeClient, err := GetSharedReqClient(chromeOpts)
	require.NoError(t, err)
	firefoxClient, err := GetSharedReqClient(firefoxOpts)
	require.NoError(t, err)
	plainClient, err := GetSharedReqClient(base)
	require.NoError(t, err)

	require.NotSame(t, chromeClient, firefoxClient)
	require.NotSame(t, firefoxClient, plainClient)
	require.NotEqual(t, buildReqClientKey(chromeOpts), buildReqClientKey(firefoxOpts))
	require.NotEqual(t, buildReqClientKey(firefoxOpts), buildReqClientKey(base))

	require.Contains(t, chromeClient.Headers.Get("User-Agent"), "Chrome/120")
	require.NotEmpty(t, chromeClient.Headers.Get("sec-ch-ua"))

	require.Contains(t, firefoxClient.Headers.Get("User-Agent"), "Firefox/120")
	require.NotContains(t, firefoxClient.Headers.Get("User-Agent"), "Chrome/")
	require.Empty(t, firefoxClient.Headers.Get("sec-ch-ua"))
}

// TestGetSharedReqClient_RejectsUnknownImpersonation stops construction on an
// unsupported profile before publishing a cache entry.
func TestGetSharedReqClient_RejectsUnknownImpersonation(t *testing.T) {
	sharedReqClients = sync.Map{}
	opts := ReqClientOptions{Timeout: time.Second, Impersonation: "unknown-browser"}
	_, err := GetSharedReqClient(opts)
	require.Error(t, err)
	_, loaded := sharedReqClients.Load(buildReqClientKey(opts))
	require.False(t, loaded)
}

// TestGetSharedReqClient_FirefoxWireHeaders sends a real request through the
// shared Firefox client and requires its wire User-Agent and Client Hints to
// match Firefox rather than Chrome.
func TestGetSharedReqClient_FirefoxWireHeaders(t *testing.T) {
	sharedReqClients = sync.Map{}
	type wireHeaders struct {
		userAgent string
		secChUA   string
	}
	received := make(chan wireHeaders, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- wireHeaders{userAgent: r.Header.Get("User-Agent"), secChUA: r.Header.Get("sec-ch-ua")}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client, err := GetSharedReqClient(ReqClientOptions{Timeout: 5 * time.Second, Impersonation: ImpersonationFirefox})
	require.NoError(t, err)
	resp, err := client.R().Get(server.URL)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)

	got := <-received
	require.Contains(t, got.userAgent, "Firefox/120.0")
	require.NotContains(t, got.userAgent, "Chrome/")
	require.Empty(t, got.secChUA)
}

// TestGetSharedReqClient_FirefoxTLSClientHello captures the first TLS flight
// from both impersonated profiles and requires distinct ClientHello JA3 values
// with the Firefox client offering HTTP/2 ALPN and TLS 1.3.
func TestGetSharedReqClient_FirefoxTLSClientHello(t *testing.T) {
	sharedReqClients = sync.Map{}
	firefoxOpts := ReqClientOptions{Timeout: 2 * time.Second, Impersonation: ImpersonationFirefox}
	chromeOpts := ReqClientOptions{Timeout: 2 * time.Second, Impersonation: ImpersonationChrome}
	firefoxClient, err := GetSharedReqClient(firefoxOpts)
	require.NoError(t, err)
	chromeClient, err := GetSharedReqClient(chromeOpts)
	require.NoError(t, err)

	firefoxHello := captureReqClientHello(t, firefoxClient)
	chromeHello := captureReqClientHello(t, chromeClient)

	require.NotEqual(t, chromeHello.JA3Hash, firefoxHello.JA3Hash)
	require.Equal(t, "771,4865-4867-4866-49195-49199-52393-52392-49196-49200-49162-49161-49171-49172-156-157-47-53,23-65281-10-11-35-16-5-34-51-43-13-45-28-65037,29-23-24-25-256-257,0", firefoxHello.JA3Raw)
	require.Contains(t, firefoxHello.ALPNProtocols, "h2")
	require.Contains(t, firefoxHello.SupportedVersions, uint16(0x0304))
	t.Logf("Firefox ClientHello JA3: %s (%s)", firefoxHello.JA3Hash, firefoxHello.JA3Raw)
}

func captureReqClientHello(t *testing.T, client *req.Client) *tlsfingerprint.CapturedClientHello {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	recordCh := make(chan []byte, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		reader := bufio.NewReader(conn)
		header, err := reader.Peek(5)
		if err != nil {
			return
		}
		recordLen := int(header[3])<<8 | int(header[4])
		record, err := reader.Peek(5 + recordLen)
		if err != nil {
			return
		}
		recordCh <- append([]byte(nil), record...)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = client.R().SetContext(ctx).Get("https://" + ln.Addr().String())
	require.Error(t, err)

	select {
	case record := <-recordCh:
		captured, err := tlsfingerprint.ParseCapturedClientHello(record)
		require.NoError(t, err)
		return captured
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for TLS ClientHello record")
		return nil
	}
}

// TestGetSharedReqClient_InvalidProxyURL supplies malformed proxy syntax to a
// cleared cache. It requires construction to return an error identifying
// invalid proxy URL parsing before a client is returned.
func TestGetSharedReqClient_InvalidProxyURL(t *testing.T) {
	sharedReqClients = sync.Map{}
	opts := ReqClientOptions{
		ProxyURL: "://missing-scheme",
		Timeout:  time.Second,
	}
	_, err := GetSharedReqClient(opts)
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid proxy URL")
}

// TestGetSharedReqClient_ProxyURLMissingHost supplies an HTTP proxy URL with
// no host. It requires construction to fail with the missing-host diagnostic
// rather than accepting unusable proxy routing.
func TestGetSharedReqClient_ProxyURLMissingHost(t *testing.T) {
	sharedReqClients = sync.Map{}
	opts := ReqClientOptions{
		ProxyURL: "http://",
		Timeout:  time.Second,
	}
	_, err := GetSharedReqClient(opts)
	require.Error(t, err)
	require.Contains(t, err.Error(), "proxy URL missing host")
}

// TestInstrumentReqClientRecordsDependency sends a request with a collector
// to a local no-content server. It requires successful HTTP status and an
// HTTP dependency metric after req transport instrumentation.
func TestInstrumentReqClientRecordsDependency(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	collector := servertiming.New(time.Now())
	ctx := servertiming.WithCollector(context.Background(), collector)
	client := InstrumentReqClient(req.C())
	response, err := client.R().SetContext(ctx).Get(server.URL)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, response.StatusCode)

	header := collector.HeaderValue(time.Now(), "bypass")
	require.True(t, strings.Contains(header, "dep_http;dur="), header)
}
