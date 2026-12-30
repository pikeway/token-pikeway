package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/pkg/timezone"
	"github.com/TokenFlux/TokenRouter/internal/routing/accessview"
	"github.com/TokenFlux/TokenRouter/internal/usage"
)

// pikeway_response_model_scenario_test.go covers usage_handler.go and
// dto/pikeway_response_model.go across list/detail projection and actor authorization.

// GetByID returns the configured row matching its identifier for detail tests.
func (s *userUsageRepoCapture) GetByID(_ context.Context, id int64) (*usage.UsageLog, error) {
	for i := range s.listRows {
		if s.listRows[i].ID == id {
			return &s.listRows[i], nil
		}
	}
	return nil, usage.ErrUsageLogNotFound
}

// TestUserUsageResponseModelListAndDetail protects both public projections and
// keeps actor authorization intact when an owner can list another member's row.
func TestUserUsageResponseModelListAndDetail(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		repo := &userUsageRepoCapture{listRows: []usage.UsageLog{{ID: 1, UserID: 42, GroupID: new(int64(7)), Model: "internal", RequestedModel: "public", UpstreamModel: new("outbound"), UpstreamResponseModel: new("response"), ModelMappingChain: new("private-chain"), ProviderStatsCost: new(1.23), Group: &accessview.GroupConfig{ID: 7, RoutingPolicy: accessview.GroupRoutingPolicy{Enabled: true, FeaturesConfig: accessview.GroupFeaturesConfig{"expose_response_model": enabled}}}}}}
		router := newUserUsageRequestTypeTestRouter(repo)
		handler := NewUsageHandler(usage.NewUsageService(repo), nil, nil, nil, timezone.NewCalendar(time.UTC))
		router.GET("/usage/:id", handler.GetByID)
		for _, path := range []string{"/usage", "/usage/1"} {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			require.Equal(t, http.StatusOK, rec.Code)
			body := rec.Body.String()
			require.Contains(t, body, `"model":"public"`)
			if enabled {
				require.Contains(t, body, `"response_model":"response"`)
			} else {
				require.NotContains(t, body, `"response_model"`)
			}
			for _, private := range []string{"private-chain", "upstream_model", "upstream_response_model", "provider_stats_cost", "provider_rate_multiplier", "routing_policy"} {
				require.NotContains(t, body, private)
			}
		}
		repo.listRows[0].UserID = 43
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/usage/1", nil))
		require.Equal(t, http.StatusForbidden, rec.Code)
		require.NotContains(t, rec.Body.String(), `"response_model"`)
	}
}
