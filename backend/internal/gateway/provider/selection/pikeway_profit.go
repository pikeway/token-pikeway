package selection

import (
	"context"
	"time"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	schedulercore "github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// pikewayStickyCache keeps a session bound to a provider this request skipped for
// its cost, so the session returns to it once the price allows it again.
type pikewayStickyCache struct{ schedulercore.StickyCache }

// pikeway_profit.go is a Pikeway addition: it connects the margin rule of
// requeststate/pikeway_profit.go to provider selection.

// pikewayProfitAllows checks one candidate. Token counting picks a provider without
// a slot and is not charged, so it is exempt. The user's platform quota is checked
// here as well.
func pikewayProfitAllows(ctx context.Context, value *gatewayprovider.ExecutionProvider) bool {
	return value == nil || schedulercore.IsSelectOnly(ctx) || requeststate.PlatformQuotaAllows(ctx, value.Record.Platform) &&
		requeststate.ProfitAllows(ctx, value.Record.ID, value.Record.BillingRateMultiplier())
}

// pikewayProfitSelection names the margin rule in the error of a failed selection.
func pikewayProfitSelection(ctx context.Context) func(*gatewayprovider.SelectionResult, schedulercore.PlatformDecision, error) (*gatewayprovider.SelectionResult, schedulercore.PlatformDecision, error) {
	return func(result *gatewayprovider.SelectionResult, decision schedulercore.PlatformDecision, err error) (*gatewayprovider.SelectionResult, schedulercore.PlatformDecision, error) {
		return result, decision, requeststate.ProfitSelectionError(ctx, err)
	}
}

func pikewayProfitSticky(cache schedulercore.StickyCache) schedulercore.StickyCache {
	if cache == nil {
		return nil
	}
	return pikewayStickyCache{cache}
}

func (c pikewayStickyCache) keeps(ctx context.Context, groupID int64, session string) bool {
	if !requeststate.ProfitRefusedAny(ctx) {
		return false
	}
	bound, err := c.GetSessionProviderID(ctx, groupID, session)
	return err == nil && requeststate.ProfitRefused(ctx, bound)
}

func (c pikewayStickyCache) SetSessionProviderID(ctx context.Context, groupID int64, session string, providerID int64, ttl time.Duration) error {
	if c.keeps(ctx, groupID, session) {
		return nil
	}
	return c.StickyCache.SetSessionProviderID(ctx, groupID, session, providerID, ttl)
}

func (c pikewayStickyCache) DeleteSessionProviderID(ctx context.Context, groupID int64, session string) error {
	if c.keeps(ctx, groupID, session) {
		return nil
	}
	return c.StickyCache.DeleteSessionProviderID(ctx, groupID, session)
}

// ReplaceSessionProviderID passes late binding changes on under the same rule.
func (c pikewayStickyCache) ReplaceSessionProviderID(ctx context.Context, groupID int64, session string, change schedulercore.StickyReplacement, ttl time.Duration) error {
	cache, ok := c.StickyCache.(schedulercore.StickyReplaceCache)
	if !ok || c.keeps(ctx, groupID, session) {
		return nil
	}
	return cache.ReplaceSessionProviderID(ctx, groupID, session, change, ttl)
}
