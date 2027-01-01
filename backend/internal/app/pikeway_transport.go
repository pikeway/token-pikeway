package app

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	gatewaytransport "github.com/TokenFlux/TokenRouter/internal/gateway/provider/transport"
	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient"
	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient/tlsfingerprint"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// pikeway_transport.go is a Pikeway addition: it counts a provider's requests
// for its RPM limit right before each one is sent, so failures and retries count
// too. Selection skips providers whose count reached the limit. Turns sent over
// an upstream WebSocket do not pass here and are not counted.

type pikewayCountingTransport struct {
	httpclient.UpstreamTransport
	rpm scheduler.RPMCache
}

func providePikewayTransport(client *gatewaytransport.Client, rpm scheduler.RPMCache) httpclient.UpstreamTransport {
	return &pikewayCountingTransport{UpstreamTransport: client, rpm: rpm}
}

func (t *pikewayCountingTransport) Do(req *http.Request, proxyURL string, providerID int64, concurrency int) (*http.Response, error) {
	t.count(req, providerID)
	return t.UpstreamTransport.Do(req, proxyURL, providerID, concurrency)
}

func (t *pikewayCountingTransport) DoWithTLS(req *http.Request, proxyURL string, providerID int64, concurrency int, profile *tlsfingerprint.Profile) (*http.Response, error) {
	t.count(req, providerID)
	return t.UpstreamTransport.DoWithTLS(req, proxyURL, providerID, concurrency, profile)
}

// count never stops a request: without Redis the limit is not enforced.
func (t *pikewayCountingTransport) count(req *http.Request, providerID int64) {
	if providerID <= 0 || !isGenerationRequest(req) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(req.Context()), time.Second)
	defer cancel()
	if _, err := t.rpm.IncrementRPM(ctx, providerID); err != nil {
		slog.Warn("pikeway_rpm_count_failed", "provider_id", providerID, "error", err)
	}
}

// isGenerationRequest tells generation calls from token counting, model lists, quota reads, etc.
func isGenerationRequest(req *http.Request) bool {
	if req == nil || req.URL == nil || req.Method != http.MethodPost {
		return false
	}
	path := strings.TrimRight(req.URL.Path, "/")
	if strings.Contains(path, "count-tokens") || strings.Contains(path, "count_tokens") {
		return false
	}
	for _, suffix := range []string{
		"/messages", "/responses", "/responses/compact", "/completions", "/embeddings", "/interactions",
		"/images/generations", "/images/edits", "/videos/generations", "/contents/generations/tasks", "/alpha/search",
		":generateContent", ":streamGenerateContent", ":embedContent", ":batchEmbedContents",
		":predict", ":predictLongRunning", ":rawPredict", ":streamRawPredict",
		"/invoke", "/invoke-with-response-stream",
	} {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return false
}
