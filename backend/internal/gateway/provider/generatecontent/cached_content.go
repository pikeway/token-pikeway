package generatecontent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/credentials"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/transport"
	"github.com/TokenFlux/TokenRouter/internal/protocol/gemini"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	gemininative "github.com/TokenFlux/TokenRouter/internal/upstream/gemini"
	"github.com/TokenFlux/TokenRouter/internal/upstream/gemini/codeassist"
	"github.com/TokenFlux/TokenRouter/internal/upstream/vertex"
)

// cached_content.go manages explicit context caches stored at Google.
// Calls are detached from the client connection: a cache created or extended at
// Google costs money whether or not the client still waits for the answer.

const (
	cachedContentCreateTimeout = 5 * time.Minute
	cachedContentChangeTimeout = 30 * time.Second
	cachedContentResponseLimit = 4 << 20
)

var aiStudioCachedContentName = regexp.MustCompile(`^cachedContents/[A-Za-z0-9_-]+$`)

// CachedContentError is an HTTP failure returned by the cache endpoint.
type CachedContentError struct {
	Status int
	Body   []byte
}

// CachedContentPreparationError marks a failure before anything was sent, so
// the state at Google is unchanged.
type CachedContentPreparationError struct{ Err error }

func (e *CachedContentError) Error() string {
	return fmt.Sprintf("gemini cached content upstream status %d", e.Status)
}

// NotFound reports that the cache expired, was deleted, or never existed.
func (e *CachedContentError) NotFound() bool {
	return e.Status == http.StatusNotFound || gemininative.IsCachedContentNotFound(e.Status, e.Body)
}

func (e *CachedContentPreparationError) Error() string { return e.Err.Error() }
func (e *CachedContentPreparationError) Unwrap() error { return e.Err }

// SupportsCachedContent reports whether a provider can hold explicit caches.
// OAuth has no such endpoint, Vertex refuses API keys for it, and a relay may
// move later requests to an account that does not hold the cache.
func SupportsCachedContent(value *gatewayprovider.ExecutionProvider) bool {
	if value == nil || value.Record.Platform != capability.PlatformGemini {
		return false
	}
	record := value.View()
	switch record.Type {
	case capability.ProviderTypeServiceAccount:
		return !record.IsVertexAPIKey()
	case capability.ProviderTypeAPIKey:
		if record.IsGeminiThirdPartyProvider() || strings.TrimSpace(record.GetCredential("api_key")) == "" {
			return false
		}
		base := strings.TrimSpace(record.GetCredential("base_url"))
		if base == "" {
			return true
		}
		parsed, err := url.Parse(base)
		return err == nil && parsed.Scheme == "https" && strings.EqualFold(parsed.Host, provider.GeminiOfficialAPIHost)
	}
	return false
}

// CreateCachedContent stores a cache at Google for the upstream model.
func (s *Gemini) CreateCachedContent(ctx context.Context, value *gatewayprovider.ExecutionProvider, model, displayName string, request *gemini.CachedContentCreate, read func(string) string) (gemini.CachedContentResource, error) {
	var none gemini.CachedContentResource
	if !gemininative.IsSafeGeminiModelPathSegment(model) {
		return none, &CachedContentPreparationError{errors.New("invalid gemini model")}
	}
	target, resource := codeassist.AIStudioBaseURL+"/v1beta/cachedContents", "models/"+model
	if record := value.View(); record.Type == capability.ProviderTypeServiceAccount {
		var err error
		target, resource, err = vertex.CachedContentCollection(record.VertexProjectID(vertex.ServiceAccountProjectID), record.VertexLocation(model), model)
		if err != nil {
			return none, &CachedContentPreparationError{err}
		}
	}
	body, err := request.UpstreamBody(resource, displayName)
	if err != nil {
		return none, &CachedContentPreparationError{err}
	}
	response, err := s.cachedContentCall(ctx, value, http.MethodPost, target, body, cachedContentCreateTimeout, read)
	if err != nil {
		return none, err
	}
	return gemini.ParseCachedContentResource(response), nil
}

// ExtendCachedContent sets the remaining lifetime of a stored cache.
func (s *Gemini) ExtendCachedContent(ctx context.Context, value *gatewayprovider.ExecutionProvider, name string, ttl time.Duration, read func(string) string) (gemini.CachedContentResource, error) {
	target, err := cachedContentURL(value, name)
	if err != nil {
		return gemini.CachedContentResource{}, err
	}
	body := []byte(`{"ttl":"` + gemini.CachedContentTTL(ttl) + `"}`)
	response, err := s.cachedContentCall(ctx, value, http.MethodPatch, target+"?updateMask=ttl", body, cachedContentChangeTimeout, read)
	if err != nil {
		return gemini.CachedContentResource{}, err
	}
	return gemini.ParseCachedContentResource(response), nil
}

// DeleteCachedContent removes a stored cache.
func (s *Gemini) DeleteCachedContent(ctx context.Context, value *gatewayprovider.ExecutionProvider, name string, read func(string) string) error {
	target, err := cachedContentURL(value, name)
	if err != nil {
		return err
	}
	_, err = s.cachedContentCall(ctx, value, http.MethodDelete, target, nil, cachedContentChangeTimeout, read)
	return err
}

func cachedContentURL(value *gatewayprovider.ExecutionProvider, name string) (string, error) {
	if value.Record.Type == capability.ProviderTypeServiceAccount {
		target, err := vertex.CachedContentURL(name)
		if err != nil {
			return "", &CachedContentPreparationError{err}
		}
		return target, nil
	}
	if !aiStudioCachedContentName.MatchString(name) {
		return "", &CachedContentPreparationError{errors.New("invalid gemini cached content name")}
	}
	return codeassist.AIStudioBaseURL + "/v1beta/" + name, nil
}

func (s *Gemini) cachedContentCall(ctx context.Context, value *gatewayprovider.ExecutionProvider, method, target string, body []byte, timeout time.Duration, read func(string) string) ([]byte, error) {
	if s.Enter != nil {
		done, err := s.Enter()
		if err != nil {
			return nil, &CachedContentPreparationError{err}
		}
		defer done()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, &CachedContentPreparationError{err}
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if value.Record.Type == capability.ProviderTypeServiceAccount {
		if s.Tokens == nil {
			return nil, &CachedContentPreparationError{errors.New("gemini token provider not configured")}
		}
		token, err := credentials.ExecutionToken(ctx, s.Tokens, value)
		if err != nil {
			return nil, &CachedContentPreparationError{err}
		}
		request.Header.Set("Authorization", "Bearer "+token)
	} else {
		request.Header.Set("x-goog-api-key", value.View().GetCredential("api_key"))
	}
	transport.ApplyExecutionHeadersWithModel(ctx, value, "", request.Header)
	transport.FinalizeRequestHeaders(value, "", read, request.Header)
	proxy := ""
	if value.Record.ProxyID != nil && value.Record.Proxy != nil {
		proxy = value.Record.Proxy.URL()
	}
	response, err := s.Transport.Do(request, proxy, value.Record.ID, value.Record.Concurrency)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= http.StatusBadRequest {
		return nil, &CachedContentError{Status: response.StatusCode, Body: s.readUpstreamErrorBody(response)}
	}
	return io.ReadAll(io.LimitReader(response.Body, cachedContentResponseLimit))
}
