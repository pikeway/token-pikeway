package provider

import (
	"context"

	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/upstream/grok"
)

// pikeway_grok_catalog.go binds manual and background model observations to one owner.

// NewPikewayGrokCatalogObserver requires atomic observation storage in production.
// Legacy in-memory stores may query models, but cannot publish unchecked results.
func NewPikewayGrokCatalogObserver(store any, transport *GrokQuotaTransport) *provider.PikewayGrokCatalogObserver {
	writer, ok := store.(provider.PikewayGrokCatalogStore)
	if !ok {
		return nil
	}
	return &provider.PikewayGrokCatalogObserver{Store: writer, BaseURL: func(ctx context.Context, value *provider.Record) string {
		return transport.baseURL(ctx, value, true)
	}}
}

func parsePikewayGrokCatalogue(body []byte) ([]string, error) {
	models, err := grok.ParsePikewayModelCatalog(body)
	return dedupeAndSortModelIDs(models), err
}

// FetchUpstreamSupportedModels observes saved Grok queries and keeps previews transient.
func (s *ModelCatalogue) FetchUpstreamSupportedModels(ctx context.Context, value *provider.Record) ([]string, error) {
	if s != nil && value != nil && value.IsGrok() && s.GrokObserver != nil {
		return s.GrokObserver.Query(ctx, value, s.fetchUpstreamSupportedModels, true)
	}
	return s.fetchUpstreamSupportedModels(ctx, value)
}
