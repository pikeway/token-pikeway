package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/pkg/timezone"
	"github.com/TokenFlux/TokenRouter/internal/site"
)

// pikeway_billing_mode_scenario_test.go checks public.go and site's public_source.go injection contract.

// billingModePublicSource supplies stored switches through the actual batched public source.
type billingModePublicSource struct{ values map[string]string }

func (s billingModePublicSource) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	values := map[string]string{}
	for _, key := range keys {
		values[key] = s.values[key]
	}
	return values, nil
}

// TestPublicBillingModeMatchesInjection covers omitted, empty, explicit and unsupported pairs.
func TestPublicBillingModeMatchesInjection(t *testing.T) {
	for _, row := range []struct {
		subscription, balance string
		enabled, disabled     bool
	}{
		{"", "", true, false},
		{"true", "false", true, false},
		{"false", "false", false, false},
		{"true", "true", true, true},
		{"false", "true", false, true},
	} {
		t.Run(row.subscription+"/"+row.balance, func(t *testing.T) {
			source := site.NewInputSource(billingModePublicSource{map[string]string{
				site.SettingKeySubscriptionEnabled: row.subscription,
				"BALANCE_PAYMENT_DISABLED":         row.balance,
			}}, site.PublicInputOptions{
				Auth:    func(map[string]string) site.PublicAuth { return site.PublicAuth{} },
				Usage:   func(map[string]string) site.PublicUsage { return site.PublicUsage{} },
				Version: func() string { return "test" },
			})
			service := site.NewPublicService(source, timezone.NewCalendar(time.UTC), "UTC")
			writer := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(writer)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/settings/public", nil)
			NewPublicHandler(service, "test").GetPublicSettings(ctx)
			require.Equal(t, http.StatusOK, writer.Code)
			var envelope struct {
				Data map[string]any `json:"data"`
			}
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &envelope))
			injection, err := service.GetPublicSettingsForInjection(context.Background())
			require.NoError(t, err)
			raw, err := json.Marshal(injection)
			require.NoError(t, err)
			var injected map[string]any
			require.NoError(t, json.Unmarshal(raw, &injected))
			for _, data := range []map[string]any{envelope.Data, injected} {
				require.Equal(t, row.enabled, data["subscription_enabled"])
				require.Equal(t, row.disabled, data["payment_balance_disabled"])
				require.NotContains(t, data, "BALANCE_PAYMENT_DISABLED")
			}
		})
	}
}
