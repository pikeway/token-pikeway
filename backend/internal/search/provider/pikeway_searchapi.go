package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/TokenFlux/TokenRouter/internal/search/contract"
)

// pikeway_searchapi.go normalizes SearchApi's Google organic results. The engine
// stays inside this adapter; gateway callers use the shared search contract.

const (
	pikewaySearchAPIEndpoint  = "https://www.searchapi.io/api/v1/search"
	pikewaySearchAPINoResults = "Google didn't return any results."
)

// PikewaySearchAPIProvider uses a normal supplier-issued Bearer credential.
type PikewaySearchAPIProvider struct {
	apiKey string
	client *http.Client
}

type pikewaySearchAPIResponse struct {
	OrganicResults []struct {
		Link    string `json:"link"`
		Title   string `json:"title"`
		Snippet string `json:"snippet"`
		Date    string `json:"date"`
	} `json:"organic_results"`
	Error string `json:"error"`
}

// NewPikewaySearchAPIProvider retains the credential and executor-owned client.
func NewPikewaySearchAPIProvider(apiKey string, client *http.Client) *PikewaySearchAPIProvider {
	return &PikewaySearchAPIProvider{apiKey: apiKey, client: client}
}

func (p *PikewaySearchAPIProvider) Name() string { return contract.ProviderTypeSearchAPI }

func (p *PikewaySearchAPIProvider) Search(ctx context.Context, req contract.SearchRequest) (*contract.SearchResponse, error) {
	count := req.MaxResults
	if count <= 0 {
		count = contract.DefaultMaxResults
	}
	query := url.Values{"engine": {"google"}, "q": {req.Query}}
	// Google ignores result-count parameters; trim the single returned page locally.
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, pikewaySearchAPIEndpoint+"?"+query.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("searchapi: build request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+p.apiKey)
	request.Header.Set("Accept", "application/json")
	body, err := pikewaySearchBody(p.client, request, p.Name(), p.apiKey)
	if err != nil {
		return nil, err
	}
	var raw pikewaySearchAPIResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("searchapi: invalid response JSON")
	}
	if raw.Error != "" && raw.Error != pikewaySearchAPINoResults {
		return nil, fmt.Errorf("searchapi: supplier reported an error")
	}
	organic := raw.OrganicResults
	if len(organic) > count {
		organic = organic[:count]
	}
	results := make([]contract.SearchResult, 0, len(organic))
	for _, result := range organic {
		results = append(results, contract.SearchResult{URL: result.Link, Title: result.Title, Snippet: result.Snippet, PageAge: result.Date})
	}
	return &contract.SearchResponse{Results: results, Query: req.Query}, nil
}
