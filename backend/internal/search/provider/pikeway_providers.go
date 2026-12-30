package provider

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/search/contract"
)

// pikeway_providers.go dispatches additional search suppliers and bounds their
// HTTP responses. Credentials and supplier response bodies never enter errors.

type pikewaySearchError struct {
	message string
	cause   error
}

func pikewayBuildProvider(cfg contract.ProviderConfig, client *http.Client) (contract.Provider, error) {
	switch cfg.Type {
	case contract.ProviderTypeExa:
		return NewPikewayExaProvider(cfg.APIKey, client), nil
	case contract.ProviderTypeSearchAPI:
		return NewPikewaySearchAPIProvider(cfg.APIKey, client), nil
	default:
		return nil, fmt.Errorf("unknown provider type %q", cfg.Type)
	}
}

func pikewaySearchBody(client *http.Client, req *http.Request, supplier, apiKey string) ([]byte, error) {
	if client == nil {
		var err error
		client, err = getSearchHTTPClient("")
		if err != nil {
			return nil, pikewaySafeSearchError(supplier, apiKey, err)
		}
	}
	// Keep the pooled transport while preventing supplier credentials from being
	// forwarded to a redirected destination (notably Exa's custom key header).
	requestClient := *client
	requestClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := requestClient.Do(req)
	if err != nil {
		return nil, pikewaySafeSearchError(supplier, apiKey, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return nil, pikewaySafeSearchError(supplier, apiKey, err)
	}
	if len(body) > maxResponseSize {
		return nil, fmt.Errorf("%s: response exceeds size limit", supplier)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: status %d", supplier, resp.StatusCode)
	}
	return body, nil
}

func pikewaySafeSearchError(supplier, apiKey string, err error) error {
	message := err.Error()
	if apiKey != "" {
		message = strings.ReplaceAll(message, apiKey, "[redacted]")
	}
	return &pikewaySearchError{message: supplier + ": " + message, cause: err}
}

func (e *pikewaySearchError) Error() string { return e.message }

func (e *pikewaySearchError) Unwrap() error { return e.cause }
