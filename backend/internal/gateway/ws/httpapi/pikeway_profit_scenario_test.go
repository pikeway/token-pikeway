package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/billing"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/identity"
	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing"
)

type groupPrices struct{}

func (groupPrices) Resolve(_ context.Context, _, _ int64, group float64) float64 { return group }

// A long connection keeps its provider, so every turn is checked at the price of now.
func TestAuthorizeTurnRestartsProfitLimit(t *testing.T) {
	key := &apikey.APIKey{ID: 1, User: &identity.User{ID: 2}, BillingMode: billing.APIKeyBillingModeBalance}
	key.Group = &routing.Group{ID: 3, RateMultiplier: 2, AllowedProtocols: []protocol.ProtocolID{protocol.ProtocolResponsesWebSocket}}
	cheaper := apikey.CopyAPIKey(key)
	group := *key.Group
	group.RateMultiplier = 1
	cheaper.Group = &group

	profit := &gatewayhttp.PikewayProfit{Rates: groupPrices{}, Rules: requeststate.ProfitRules{
		Deduction: func(context.Context, int64) (float64, bool) { return 0, true },
		Peak:      func(context.Context, int64, time.Time) float64 { return 1 },
		Cost:      func(context.Context, int64) (float64, bool) { return 1.5, true },
	}}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	c.Set("gateway_effective_key", key)
	profit.Middleware(func(*gin.Context) {})(c)
	ctx := c.Request.Context()
	require.True(t, requeststate.ProfitAllows(ctx, 10, 1.5))
	require.True(t, requeststate.ProfitStillAllows(ctx, 10))

	adapter := &openAIWSEntryAdapter{c: c, key: key, bindings: Bindings{
		Keys:         &turnAuthentication{key: cheaper},
		CheckFunding: func(context.Context, *apikey.APIKey, *billing.UserSubscription, string, bool) error { return nil },
	}}
	require.NoError(t, adapter.AuthorizeTurn(ctx))
	_, ok, err := gatewayhttp.PikewayProfitAfterAcquire(ctx, 10, nil, true, nil)
	require.False(t, ok)
	require.True(t, requeststate.IsProfitLimit(err))
}
