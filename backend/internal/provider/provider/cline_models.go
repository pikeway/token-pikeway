package provider

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
)

// cline_models.go completes Cline's model list. The public list leaves out the
// models of the ClinePass subscription and the free models, which the official
// client reads from a separate address.

// clineRecommendedModelsURL names the ClinePass and free models.
const clineRecommendedModelsURL = "https://api.cline.bot/api/v1/ai/cline/recommended-models"

// withClineWalletModels adds the ClinePass and free models to models. It sends
// the credentials of the list request only to the official host, so a relay
// keeps its own list. A failure leaves models unchanged.
func (s *ModelCatalogue) withClineWalletModels(list *http.Request, value *providercore.Record, models []string) []string {
	target, err := url.Parse(clineRecommendedModelsURL)
	if err != nil || !strings.EqualFold(list.URL.Scheme, target.Scheme) || !strings.EqualFold(list.URL.Host, target.Host) {
		return models
	}
	req := list.Clone(list.Context())
	req.URL, req.Host = target, target.Host
	body, err := s.readUpstreamModels(req, value)
	if err != nil {
		slog.Warn("cline_recommended_models_failed", "provider_id", value.ID, "error", err)
		return models
	}
	type entry struct {
		ID string `json:"id"` // full model name with its wallet prefix
	}
	var recommended struct {
		ClinePass []entry `json:"clinePass"` // subscription models
		Free      []entry `json:"free"`      // free models
	}
	if err := json.Unmarshal(body, &recommended); err != nil {
		slog.Warn("cline_recommended_models_invalid", "provider_id", value.ID, "error", err)
		return models
	}
	for _, model := range append(recommended.ClinePass, recommended.Free...) {
		models = append(models, model.ID)
	}
	return dedupeAndSortModelIDs(models)
}
