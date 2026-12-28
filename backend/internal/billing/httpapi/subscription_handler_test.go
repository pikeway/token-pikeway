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

	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/billing/testkit"
	"github.com/TokenFlux/TokenRouter/internal/identity/httpapi/authctx"
)

// progressRepo returns one grant for list and single reads.
type progressRepo struct {
	testkit.SubscriptionRepositoryNoop
	row     billing.UserSubscription
	lookups int // single reads
}

func (r *progressRepo) ListActiveByUserID(context.Context, int64) ([]billing.UserSubscription, error) {
	return []billing.UserSubscription{r.row}, nil
}

func (r *progressRepo) GetByID(context.Context, int64) (*billing.UserSubscription, error) {
	r.lookups++
	row := r.row
	return &row, nil
}

// TestGetProgressUsesNormalizedWindows lists a grant whose windows ended but were not
// reset in storage yet. Subscription and progress must agree that nothing is used, and
// a single progress read must say the same.
func TestGetProgressUsesNormalizedWindows(t *testing.T) {
	now := time.Now()
	ended := now.AddDate(0, 0, -32)
	limit := 10.0
	repo := &progressRepo{row: billing.UserSubscription{
		ID: 1, UserID: 23, PlanID: 4, Status: billing.SubscriptionStatusActive,
		StartsAt: now.AddDate(0, 0, -40), ExpiresAt: now.AddDate(0, 0, 40),
		DailyLimitUSD: &limit, WeeklyLimitUSD: &limit, MonthlyLimitUSD: &limit,
		DailyWindowStart: &ended, WeeklyWindowStart: &ended, MonthlyWindowStart: &now,
		DailyUsageUSD: 10, WeeklyUsageUSD: 9, MonthlyUsageUSD: 8,
	}}
	service := billing.NewSubscriptionService(nil, repo, nil)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/subscriptions/progress", nil)
	c.Set(string(authctx.ContextKeyUser), authctx.AuthSubject{UserID: 23})

	(&SubscriptionHandler{subscriptionService: service}).GetProgress(c)

	require.Equal(t, http.StatusOK, rec.Code)
	var body struct {
		Data []SubscriptionProgressInfo `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Data, 1)
	require.Zero(t, body.Data[0].Subscription.DailyUsageUSD)
	progress := body.Data[0].Progress
	require.Nil(t, progress.Daily)
	require.Nil(t, progress.Weekly)
	require.Equal(t, 8.0, progress.Monthly.UsedUSD)
	require.Zero(t, repo.lookups, "the list already holds the grant")

	single, err := service.GetSubscriptionProgress(context.Background(), 1)
	require.NoError(t, err)
	require.Nil(t, single.Daily)
	require.Nil(t, single.Weekly)
	require.Equal(t, 8.0, single.Monthly.UsedUSD)
	require.Equal(t, 10.0, repo.row.DailyUsageUSD)
}
