package generatecontent

import (
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/upstream/gemini"
)

// pikeway_vertex.go selects API-key authentication without changing Vertex routing.
func applyPikewayVertexAPIKeyPlan(plan *gemini.RequestPlan, value *provider.Record) {
	if value.IsVertexAPIKey() {
		plan.Mode = gemini.VertexAPIKeyCredential
	}
}
