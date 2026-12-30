package httpapi

import (
	"context"

	"github.com/TokenFlux/TokenRouter/internal/provider"
)

// pikeway_grok_diagnostics.go attaches advisory catalog trust only to individual
// administrator reads; public provider projections remain unchanged.

// PikewayGrokDiagnosticFields extends the administrator detail response.
type PikewayGrokDiagnosticFields struct {
	GrokModelDiagnostics *provider.PikewayGrokDiagnostics `json:"grok_model_diagnostics,omitempty"`
}

func (h *ManagementHandler) pikewayProviderDetail(ctx context.Context, value *provider.Record) ProviderWithConcurrency {
	result := h.presenter.Present(ctx, value)
	result.GrokModelDiagnostics = h.models.PikewayGrokDiagnostics(ctx, value)
	return result
}
