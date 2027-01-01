package httpclient

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient/tlsfingerprint"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
)

// pikeway_outbound.go observes actual RoundTrip entries without changing the
// shared transport or its redirect, timeout, retry and connection policies.

type pikewayOutboundTransport struct {
	base       http.RoundTripper
	providerID int64
	selection  telemetry.PikewayTransportSelection
}

func pikewayObserveOutbound(client *http.Client, req *http.Request, opts UpstreamRequestOptions) *http.Client {
	if client == nil || req == nil || !telemetry.PikewayOutboundEnabled(req.Context()) {
		return client
	}
	selection := telemetry.PikewayTransportSelection{Mode: opts.Protocol.CacheVariant, TLSBackend: "standard", HTTP2: opts.Protocol.HTTP2, DisableHTTP2: opts.Protocol.DisableHTTP2}
	if proxy, err := url.Parse(opts.ProxyURL); err == nil {
		selection.ProxyScheme = strings.ToLower(proxy.Scheme)
	}
	if opts.TLSProfile != nil {
		selection.TLSBackend = "utls"
		digest := sha256.Sum256([]byte(tlsfingerprint.CacheKey(opts.TLSProfile)))
		selection.ProfileDigest = hex.EncodeToString(digest[:])
		if selection.ProxyScheme == "https" {
			selection.TLSBackend = "standard_https_proxy_fallback"
		}
	}
	settings, _ := json.Marshal(struct {
		Settings  UpstreamSettings
		Protocol  TransportProtocol
		Isolation string
	}{opts.Settings, opts.Protocol, opts.Isolation})
	digest := sha256.Sum256(settings)
	selection.SettingsDigest = hex.EncodeToString(digest[:])
	clone := *client
	base := clone.Transport
	if base == nil {
		return client
	}
	clone.Transport = &pikewayOutboundTransport{base: base, providerID: opts.ProviderID, selection: selection}
	return &clone
}

func (t *pikewayOutboundTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	selection := t.selection
	if req.URL != nil && strings.EqualFold(req.URL.Scheme, "http") {
		selection.TLSBackend = "none"
	}
	done := telemetry.BeginPikewayOutbound(req, t.providerID, selection)
	res, err := t.base.RoundTrip(req)
	done(res, err)
	return res, err
}
