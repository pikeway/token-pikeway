package httpapi

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/gateway/moderationflow"
	"github.com/TokenFlux/TokenRouter/internal/identity"
	"github.com/TokenFlux/TokenRouter/internal/team"
)

// pikeway_risk_exceptions_test.go checks hydrated actor identity and local-only
// session behavior while preserving policy recording and upstream evidence.

type pikewayRiskModerator struct {
	ModerationPort
	allowed int64
	seen    []int64
}

func (m *pikewayRiskModerator) PikewayRiskException(_ context.Context, id int64) bool {
	m.seen = append(m.seen, id)
	return id == m.allowed
}

func TestPikewayRiskExceptionUsesAuthenticatedActor(t *testing.T) {
	teamID := int64(4)
	now := time.Now()
	member := &apikey.APIKey{
		UserID: 17, CreatedAt: now, TeamID: &teamID,
		User:           &identity.User{ID: 99, Status: identity.StatusActive},
		ActorUser:      &identity.User{ID: 17, Status: identity.StatusActive},
		Team:           &team.Team{ID: teamID, Status: "active"},
		TeamMembership: &team.TeamMembership{TeamID: teamID, UserID: 17, JoinedAt: now.Add(-time.Hour)},
	}
	policy := &pikewayRiskModerator{allowed: 99}
	require.False(t, PikewayRiskException(t.Context(), policy, member), "payer must not confer an exception")
	require.Equal(t, []int64{17}, policy.seen)
	policy.allowed = 17
	require.True(t, PikewayRiskException(t.Context(), policy, member))
	member.ActorUser = nil
	require.False(t, PikewayRiskException(t.Context(), policy, member))
	member.ActorUser = &identity.User{ID: 99, Status: identity.StatusActive}
	require.False(t, PikewayRiskException(t.Context(), policy, member))
	member.ActorUser.ID = 17
	member.TeamMembership.JoinedAt = now.Add(time.Second)
	require.False(t, PikewayRiskException(t.Context(), policy, member))
	personal := &apikey.APIKey{UserID: 17, User: &identity.User{ID: 17, Status: identity.StatusActive}}
	require.True(t, PikewayRiskException(t.Context(), policy, personal))
	personal.User.Status = identity.StatusDisabled
	require.False(t, PikewayRiskException(t.Context(), policy, personal))
}

func TestPikewayRiskExceptionSkipsOnlyLocalSessionPlan(t *testing.T) {
	policy := &pikewayRiskModerator{allowed: 17}
	key := &apikey.APIKey{UserID: 17, User: &identity.User{ID: 17, Status: identity.StatusActive}}
	h := &CyberHandler{moderator: policy}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	plan := moderationflow.BlockPlan{ScopeKey: "scope", Keys: []string{"existing"}}
	require.False(t, h.GroupInScope(c, key))
	require.Empty(t, h.pikewayRiskBlockPlan(t.Context(), key, plan).Keys)
	policy.allowed = 18
	require.Equal(t, plan, h.pikewayRiskBlockPlan(t.Context(), key, plan))
}

var _ ModerationPort = (*pikewayRiskModerator)(nil)
