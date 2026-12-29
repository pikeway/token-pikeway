package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/billing"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// userPrices gives user 5 a price of their own in every group.
type userPrices struct{}

func (userPrices) Resolve(_ context.Context, user, _ int64, group float64) float64 {
	if user == 5 {
		return 0.5
	}
	return group
}

func TestPikewayProfitRate(t *testing.T) {
	p := &PikewayProfit{Rates: userPrices{}}
	group := &routing.Group{ID: 3, RateMultiplier: 2}
	plan := &billing.UserSubscription{Plan: &billing.SubscriptionPlan{GroupRateMultipliers: map[int64]float64{3: 1.5}}}
	for _, tc := range []struct {
		name  string
		payer int64
		mode  string
		sub   *billing.UserSubscription
		want  float64
	}{
		{"group price", 4, "", nil, 2},
		{"user's own price", 5, "", nil, 0.5},
		{"plan price", 5, "", plan, 1.5},
		{"subscription without an own price", 5, "", &billing.UserSubscription{}, 2},
		{"key pays from the wallet", 5, billing.APIKeyBillingModeBalance, plan, 0.5},
	} {
		require.InDelta(t, tc.want, p.Rate(tc.payer, tc.mode, tc.sub)(t.Context(), group), 1e-12, tc.name)
	}
}

func TestPikewayProfitRequest(t *testing.T) {
	cost := 0.5
	p := &PikewayProfit{Rates: userPrices{}, Rules: requeststate.ProfitRules{
		Deduction: func(context.Context, int64) (float64, bool) { return 0.25, true },
		Peak:      func(context.Context, int64, time.Time) float64 { return 1 },
		Cost:      func(context.Context, int64) (float64, bool) { return cost, true },
	}}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set("gateway_effective_key", &apikey.APIKey{UserID: 4, Group: &routing.Group{ID: 3, RateMultiplier: 1}})
	p.Middleware(func(*gin.Context) {})(c)
	require.True(t, requeststate.ProfitAllows(c.Request.Context(), 10, cost))
	require.False(t, requeststate.ProfitAllows(c.Request.Context(), 11, 0.8))

	// The slot is given back when the provider became too expensive meanwhile.
	released := 0
	acquire := func(resources *AttemptResources) bool {
		started := false
		_, ok := resources.AcquireOpenAIProviderSlot(c, nil, "", &gatewayprovider.SelectionResult{
			Provider: &gatewayprovider.ExecutionProvider{Record: providercore.Record{ID: 10}}, Acquired: true, ReleaseFunc: func() { released++ },
		}, false, &started, zap.NewNop(), nil)
		return ok
	}
	require.True(t, acquire(&AttemptResources{}))
	cost = 0.8
	require.True(t, acquire(&AttemptResources{PikewayReselects: true}), "the conversation loop checks and selects again")
	require.Zero(t, released)
	require.False(t, acquire(&AttemptResources{}))
	require.Equal(t, 1, released)
	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	require.Contains(t, recorder.Body.String(), "price limit")

	// A request that moved to a cheaper group follows that group's price.
	PublishTextFunding(c, &apikey.APIKey{UserID: 5, Group: &routing.Group{ID: 4, RateMultiplier: 1}}, nil)
	ctx := requeststate.WithGroup(c.Request.Context(), &routing.Group{ID: 4, RateMultiplier: 1})
	require.True(t, requeststate.ProfitAllows(ctx, 12, 0.375), "the user's own price 0.5 x 0.75")
	require.False(t, requeststate.ProfitAllows(ctx, 13, 0.4))

	err := requeststate.ProfitSelectionError(ctx, scheduler.ErrNoAvailableProviders)
	require.ErrorIs(t, err, scheduler.ErrNoAvailableProviders)
	require.True(t, HandleOpenAISelectionBusinessError(c, err, false))
	require.Equal(t, SelectionErrorResponse{Status: http.StatusServiceUnavailable, ErrType: "api_error", Message: requeststate.ProfitLimitMessage}, DiagnoseRequestSelection(c, nil, nil, "", "", ""))
}

func TestPikewayQuotaAnswers429(t *testing.T) {
	var asked int64
	p := &PikewayProfit{
		Rules: requeststate.ProfitRules{Deduction: func(context.Context, int64) (float64, bool) { return 0, false }},
		Blocked: func(_ context.Context, user int64) map[string]string {
			asked = user
			return map[string]string{"openai": "daily"}
		},
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set("gateway_effective_key", &apikey.APIKey{UserID: 4, Group: &routing.Group{ID: 3, RateMultiplier: 1}})
	p.Middleware(func(*gin.Context) {})(c)
	ctx := c.Request.Context()
	require.True(t, requeststate.PlatformQuotaAllows(ctx, "anthropic"))
	require.False(t, requeststate.PlatformQuotaAllows(ctx, "openai"))
	require.Equal(t, int64(4), asked)
	err := requeststate.ProfitSelectionError(ctx, scheduler.ErrNoAvailableProviders)
	require.ErrorIs(t, err, scheduler.ErrNoAvailableProviders)
	problem := DiagnoseRequestSelection(c, nil, nil, "", "", "")
	require.Equal(t, http.StatusTooManyRequests, problem.Status)
	require.Equal(t, "Your daily spending limit for openai is used up", problem.Message)
	require.True(t, HandleOpenAISelectionBusinessError(c, err, false))
}
