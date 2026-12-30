//go:build integration

package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	dbent "github.com/TokenFlux/TokenRouter/ent"
	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/identity"
	"github.com/TokenFlux/TokenRouter/internal/pkg/pagination"
	"github.com/TokenFlux/TokenRouter/internal/pkg/timezone"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/team"
	"github.com/TokenFlux/TokenRouter/internal/usage"
	"github.com/TokenFlux/TokenRouter/internal/usage/postgres/query"
)

// pikeway_response_model_integration_test.go checks current policy hydration,
// batched group reads, and team SQL disclosure using isolated PostgreSQL.

// TestUsageResponseModelDisclosure exercises current policy changes against the
// real list, detail and team SQL paths. One group query hydrates an entire page.
func TestUsageResponseModelDisclosure(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	tx := integrationDB
	repo := NewUsageLogRepositoryWithSQL(client, tx, timezone.NewCalendar(time.UTC))
	actor := mustCreateUser(t, client, &identity.User{Email: "response-model@example.com"})
	key := mustCreateApiKey(t, client, &apikey.APIKey{UserID: actor.ID, Key: "sk-response-model"})
	provider := mustCreateProvider(t, client, &providercore.Record{Name: "response-model"})
	group := mustCreateGroup(t, client, &routing.Group{Name: "response-model", RateMultiplier: 1})
	entity, err := client.Team.Create().SetName("response-model").SetStatus("active").SetMemberLimit(10).Save(ctx)
	require.NoError(t, err)
	now := time.Now().UTC()
	for i := range 12 {
		row := &usage.UsageLog{UserID: actor.ID, TeamID: &entity.ID, APIKeyID: key.ID, ProviderID: provider.ID, GroupID: &group.ID, RequestID: fmt.Sprintf("response-model-%d", i), Model: "internal", RequestedModel: "public", UpstreamModel: new("outbound"), UpstreamResponseModel: new(" response "), CreatedAt: now}
		_, err := repo.Create(ctx, row)
		require.NoError(t, err)
	}
	groupQueries := 0
	client.Group.Intercept(dbent.InterceptFunc(func(next dbent.Querier) dbent.Querier {
		return dbent.QuerierFunc(func(ctx context.Context, q dbent.Query) (dbent.Value, error) {
			groupQueries++
			return next.Query(ctx, q)
		})
	}))
	for _, policy := range []struct {
		raw    string
		expose bool
	}{
		{`{}`, false},
		{`{"enabled":true,"features_config":{"expose_response_model":true}}`, true},
		{`{"enabled":true,"features_config":{"expose_response_model":false}}`, false},
		{`{"enabled":false,"features_config":{"expose_response_model":true}}`, false},
		{`{"enabled":true,"features_config":{"expose_response_model":"true"}}`, false},
	} {
		_, err := client.Group.UpdateOneID(group.ID).SetRoutingPolicy(json.RawMessage(policy.raw)).Save(ctx)
		require.NoError(t, err)
		groupQueries = 0
		logs, _, err := repo.ListWithFilters(ctx, pagination.PaginationParams{Page: 1, PageSize: 20}, usage.UsageLogFilters{UserID: actor.ID})
		require.NoError(t, err)
		require.Len(t, logs, 12)
		require.Equal(t, 1, groupQueries, "one batch query for all usage rows")
		for i := range logs {
			require.NotNil(t, logs[i].Group)
			require.Equal(t, policy.expose, logs[i].Group.RoutingPolicy.Enabled && logs[i].Group.RoutingPolicy.FeaturesConfig.ResponseModelExposed())
		}
		groupQueries = 0
		detail, err := repo.GetByID(ctx, logs[0].ID)
		require.NoError(t, err)
		require.Equal(t, 1, groupQueries, "detail loads its current group once")
		require.Equal(t, logs[0].Group.RoutingPolicy, detail.Group.RoutingPolicy)
		teamRows, total, err := query.ListUsageLogs(ctx, tx, entity.ID, team.TeamUsageQuery{From: now.Add(-time.Hour), To: now.Add(time.Hour), Limit: 20})
		require.NoError(t, err)
		require.EqualValues(t, 12, total)
		require.Len(t, teamRows, 12)
		for _, row := range teamRows {
			if policy.expose {
				require.Equal(t, new("response"), row.ResponseModel)
			} else {
				require.Nil(t, row.ResponseModel)
			}
		}
	}
	// Historical fallbacks and equality suppression use the same SQL and Go result.
	_, err = client.Group.UpdateOneID(group.ID).SetRoutingPolicy(json.RawMessage(`{"enabled":true,"features_config":{"expose_response_model":true}}`)).Save(ctx)
	require.NoError(t, err)
	for _, evidence := range []struct {
		response, upstream any
		want               *string
	}{
		{" ", " outbound ", new("outbound")},
		{nil, nil, new("internal")},
		{"public", "outbound", nil},
	} {
		_, err = tx.ExecContext(ctx, "UPDATE usage_logs SET upstream_response_model=$1,upstream_model=$2 WHERE group_id=$3", evidence.response, evidence.upstream, group.ID)
		require.NoError(t, err)
		logs, _, err := repo.ListWithFilters(ctx, pagination.PaginationParams{Page: 1, PageSize: 20}, usage.UsageLogFilters{UserID: actor.ID})
		require.NoError(t, err)
		require.Equal(t, "public", logs[0].RequestedModel)
		require.Equal(t, "internal", logs[0].Model)
		teamRows, _, err := query.ListUsageLogs(ctx, tx, entity.ID, team.TeamUsageQuery{From: now.Add(-time.Hour), To: now.Add(time.Hour), Limit: 20})
		require.NoError(t, err)
		require.Equal(t, evidence.want, teamRows[0].ResponseModel)
	}
	require.NoError(t, client.Group.DeleteOneID(group.ID).Exec(ctx))
	logs, _, err := repo.ListWithFilters(ctx, pagination.PaginationParams{Page: 1, PageSize: 20}, usage.UsageLogFilters{UserID: actor.ID})
	require.NoError(t, err)
	require.Nil(t, logs[0].Group)
	detail, err := repo.GetByID(ctx, logs[0].ID)
	require.NoError(t, err)
	require.Nil(t, detail.Group)
	teamRows, _, err := query.ListUsageLogs(ctx, tx, entity.ID, team.TeamUsageQuery{From: now.Add(-time.Hour), To: now.Add(time.Hour), Limit: 20})
	require.NoError(t, err)
	require.Nil(t, teamRows[0].ResponseModel)
}
