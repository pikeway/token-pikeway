package httpapi

import (
	"context"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/gateway/moderationflow"
)

// pikeway_risk_exceptions.go limits local session exceptions to hydrated,
// authenticated actors. Funding owners cannot confer exceptions on team members.

type pikewayRiskPolicy interface {
	PikewayRiskException(context.Context, int64) bool
}

func PikewayRiskException(ctx context.Context, moderator ModerationPort, key *apikey.APIKey) bool {
	policy, ok := moderator.(pikewayRiskPolicy)
	if !ok || key == nil || key.UserID <= 0 {
		return false
	}
	if key.TeamID != nil {
		if key.Team == nil || key.Team.ID != *key.TeamID || key.Team.Status != "active" ||
			key.TeamMembership == nil || key.TeamMembership.TeamID != *key.TeamID ||
			key.TeamMembership.UserID != key.UserID || key.TeamMembership.JoinedAt.After(key.CreatedAt) ||
			key.ActorUser == nil || key.ActorUser.ID != key.UserID || !key.ActorUser.IsActive() ||
			key.User == nil || !key.User.IsActive() {
			return false
		}
	} else if key.User == nil || key.User.ID != key.UserID || !key.User.IsActive() {
		return false
	}
	return policy.PikewayRiskException(ctx, key.UserID)
}

func (h *CyberHandler) pikewayRiskBlockPlan(c context.Context, key *apikey.APIKey, plan moderationflow.BlockPlan) moderationflow.BlockPlan {
	if PikewayRiskException(c, h.moderator, key) {
		return moderationflow.BlockPlan{}
	}
	return plan
}
