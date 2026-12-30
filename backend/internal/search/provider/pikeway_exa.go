package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/search/contract"
)

// pikeway_exa.go adapts keyed Exa searches without owning selection or quota.

const pikewayExaEndpoint = "https://api.exa.ai/search"

// PikewayExaProvider uses the executor's shared client and request context.
type PikewayExaProvider struct {
	apiKey string
	client *http.Client
}

type pikewayExaRequest struct {
	Query      string `json:"query"`
	NumResults int    `json:"numResults"`
	Contents   struct {
		Highlights bool `json:"highlights"`
	} `json:"contents"`
}

type pikewayExaResponse struct {
	Results []struct {
		URL           string   `json:"url"`
		Title         string   `json:"title"`
		PublishedDate string   `json:"publishedDate"`
		Highlights    []string `json:"highlights"`
	} `json:"results"`
}

// NewPikewayExaProvider retains the credential and the executor-owned client.
func NewPikewayExaProvider(apiKey string, client *http.Client) *PikewayExaProvider {
	return &PikewayExaProvider{apiKey: apiKey, client: client}
}

func (p *PikewayExaProvider) Name() string { return contract.ProviderTypeExa }

func (p *PikewayExaProvider) Search(ctx context.Context, req contract.SearchRequest) (*contract.SearchResponse, error) {
	count := req.MaxResults
	if count <= 0 {
		count = contract.DefaultMaxResults
	}
	payload := pikewayExaRequest{Query: req.Query, NumResults: count}
	payload.Contents.Highlights = true
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("exa: encode request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, pikewayExaEndpoint, bytes.NewReader(encoded))
	if err != nil {
		return nil, fmt.Errorf("exa: build request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-API-Key", p.apiKey)
	body, err := pikewaySearchBody(p.client, request, p.Name(), p.apiKey)
	if err != nil {
		return nil, err
	}
	var raw pikewayExaResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("exa: invalid response JSON")
	}
	results := make([]contract.SearchResult, 0, len(raw.Results))
	for _, result := range raw.Results {
		results = append(results, contract.SearchResult{URL: result.URL, Title: result.Title, Snippet: strings.Join(result.Highlights, "\n"), PageAge: result.PublishedDate})
	}
	return &contract.SearchResponse{Results: results, Query: req.Query}, nil
}
