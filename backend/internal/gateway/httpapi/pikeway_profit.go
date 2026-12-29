package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/routing"
)

// pikeway_profit.go is a Pikeway addition: it starts the margin rule of
// requeststate/pikeway_profit.go for a request and answers when the rule leaves
// no provider.

const pikewayProfitKey = "pikeway.profit"

var errPikewayProfitAfterWait = errors.New("provider cost rose above the group's limit")

// PikewayProfit holds the readers behind the margin rule.
type PikewayProfit struct {
	Rules requeststate.ProfitRules
	Rates billing.WalletRateReader
	// Blocked returns the platforms a user has used up; nil turns the limits off.
	Blocked func(ctx context.Context, userID int64) map[string]string
}

// pikewayRefusal marks the request for the ops log and shapes the answer.
func pikewayRefusal(c *gin.Context, refusal requeststate.Refusal) SelectionErrorResponse {
	if refusal.Quota {
		MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
		return SelectionErrorResponse{Status: http.StatusTooManyRequests, ErrType: "rate_limit_error", Message: refusal.Message}
	}
	MarkOpsRoutingCapacityLimited(c)
	return SelectionErrorResponse{Status: http.StatusServiceUnavailable, ErrType: "api_error", Message: refusal.Message}
}

// WithQuota adds the payer's platform limits to a request.
func (p *PikewayProfit) WithQuota(ctx context.Context, payer int64) context.Context {
	if p.Blocked == nil {
		return ctx
	}
	return requeststate.WithPlatformQuota(ctx, func(ctx context.Context) map[string]string { return p.Blocked(ctx, payer) })
}

func pikewayPayer(key *apikey.APIKey) int64 {
	if key.User != nil {
		return key.User.ID
	}
	return key.UserID
}

// Rate returns the multiplier the customer pays before the peak factor. A
// subscription uses its plan's price for the group; otherwise the user's own price
// comes before the group's.
func (p *PikewayProfit) Rate(payer int64, mode string, sub *billing.UserSubscription) requeststate.ProfitRate {
	if mode == billing.APIKeyBillingModeBalance {
		sub = nil
	}
	return func(ctx context.Context, group *routing.Group) float64 {
		if sub != nil && sub.Plan != nil {
			row := billing.SettlementSubscription{PlanGroupRateMultipliers: sub.Plan.GroupRateMultipliers}
			return billing.SettlementSubscriptionRateMultiplier(row, &group.ID, group.RateMultiplier, 1)
		}
		return billing.GatewayWalletRate(ctx, p.Rates, payer, group.ID, group.RateMultiplier, sub)
	}
}

func (p *PikewayProfit) keyRate(key *apikey.APIKey, sub *billing.UserSubscription) requeststate.ProfitRate {
	return p.Rate(pikewayPayer(key), key.BillingMode, sub)
}

// Middleware starts the rule before next, the group assignment guard every
// gateway chain has right after API key authentication.
func (p *PikewayProfit) Middleware(next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if key, ok := EffectiveAPIKey(c); ok && key != nil && key.Group != nil {
			sub, _ := SubscriptionFromContext(c)
			c.Set(pikewayProfitKey, p)
			ctx := p.WithQuota(c.Request.Context(), pikewayPayer(key))
			c.Request = c.Request.WithContext(requeststate.WithProfitGuard(ctx, p.Rules, key.Group, p.keyRate(key, sub)))
		}
		next(c)
	}
}

func replacePikewayProfitFunding(c *gin.Context, key *apikey.APIKey, sub *billing.UserSubscription) {
	if p, ok := c.Value(pikewayProfitKey).(*PikewayProfit); ok && key != nil {
		requeststate.ReplaceProfitFunding(c.Request.Context(), key.Group, p.keyRate(key, sub))
	}
}

// RestartPikewayProfit computes the limit of the next WebSocket turn from the
// prices of now.
func RestartPikewayProfit(ctx context.Context, c *gin.Context, key *apikey.APIKey, sub *billing.UserSubscription) {
	if c == nil {
		return
	}
	if p, ok := c.Value(pikewayProfitKey).(*PikewayProfit); ok && key != nil {
		requeststate.RestartPlatformQuota(ctx)
		requeststate.RestartProfitGuard(ctx, key.Group, p.keyRate(key, sub))
	}
}

// PikewayProfitAfterAcquire gives the slot back when the provider has become too
// expensive for the request.
func PikewayProfitAfterAcquire(ctx context.Context, providerID int64, release func(), ok bool, err error) (func(), bool, error) {
	if err != nil || !ok || requeststate.ProfitStillAllows(ctx, providerID) {
		return release, ok, err
	}
	if release != nil {
		release()
	}
	return nil, false, requeststate.ProfitSelectionError(ctx, errPikewayProfitAfterWait)
}

func (h *AttemptResources) pikewayProfitAfterWait(c *gin.Context, slot *SelectedProviderSlot, release func(), ok bool, writeError func(int, string, string, string)) (func(), bool) {
	if !ok || slot == nil || h.PikewayReselects || requeststate.ProfitStillAllows(c.Request.Context(), slot.ProviderID) {
		return release, ok
	}
	if release != nil {
		release()
	}
	MarkOpsRoutingCapacityLimited(c)
	writeError(http.StatusServiceUnavailable, "api_error", "", requeststate.ProfitLimitMessage)
	return nil, false
}

// WritePikewayProfitError answers a request whose selection failed because of the
// rule; false leaves the answer to the caller.
func WritePikewayProfitError(c *gin.Context) bool {
	refusal, refused := requeststate.RequestRefusal(c.Request.Context())
	if !refused {
		return false
	}
	problem := pikewayRefusal(c, refusal)
	DefaultOpenAIErrorOutput().WriteError(c, problem.Status, problem.ErrType, problem.Message)
	return true
}
