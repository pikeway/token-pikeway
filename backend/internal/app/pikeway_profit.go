package app

import (
	"context"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/config"
	"github.com/TokenFlux/TokenRouter/internal/creative"
	creativeprovider "github.com/TokenFlux/TokenRouter/internal/creative/provider"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayimage "github.com/TokenFlux/TokenRouter/internal/gateway/image"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/images"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/selection"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	providerpostgres "github.com/TokenFlux/TokenRouter/internal/provider/postgres"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	routingpostgres "github.com/TokenFlux/TokenRouter/internal/routing/postgres"
	"github.com/TokenFlux/TokenRouter/internal/settings"
)

// pikeway_profit.go is a Pikeway addition: it assembles the margin rule of the groups.

func providePikewayProfitControl(groups *routingpostgres.GroupStore, store *settings.Store) *pikeway.ProfitControlService {
	return pikeway.NewProfitControlService(groups, store)
}

// providePikewayProfit reads prices from the same places as billing does.
func providePikewayProfit(quotas *pikeway.PlatformQuotaService, rules *pikeway.ProfitControlService, prices *billing.PriceResolver, rates *gatewayBillingRates, providers *providerpostgres.ProviderStore) *gatewayhttp.PikewayProfit {
	return &gatewayhttp.PikewayProfit{
		Rates:   rates.Forward,
		Blocked: quotas.Blocked,
		Rules: requeststate.ProfitRules{
			Deduction: rules.Deduction,
			Peak: func(ctx context.Context, groupID int64, at time.Time) float64 {
				policy := prices.BillingSettings(ctx, &groupID)
				return policy.PeakMultiplierAt(at.In(time.Local))
			},
			Cost: func(ctx context.Context, id int64) (float64, bool) {
				record, err := providers.GetByID(ctx, id)
				if err != nil || record == nil {
					return 0, false
				}
				return record.BillingRateMultiplier(), true
			},
		},
	}
}

// providePikewayCreativeExecutor adds the rule to Creative Studio tasks, which run
// without an HTTP request.
func providePikewayCreativeExecutor(cfg *config.Config, groups creativeprovider.ExecutionGroups, targets *images.Dependencies, generic *selection.Generic, choices *selection.Compatible, attributes *routing.ModelAttributeService, profit *gatewayhttp.PikewayProfit) *creative.Executor {
	out := provideCreativeExecutor(cfg, groups, targets, generic, choices, attributes)
	pick := out.Select
	out.Select = func(ctx context.Context, platform string, run creative.CreativeRun) (*creative.Selection, error) {
		selected, err := pick(pikewayCreativeProfit(ctx, profit, run), platform, run)
		if selected != nil {
			execute := selected.ExecuteAttempt // may select a replacement
			selected.ExecuteAttempt = func(ctx context.Context, run creative.CreativeRun, payload gatewayimage.TaskPayload) (*gatewayimage.ExecuteResult, error) {
				return execute(pikewayCreativeProfit(ctx, profit, run), run, payload)
			}
		}
		return selected, err
	}
	return out
}

// pikewayCreativeProfit uses the price saved with the task, peak factor included.
func pikewayCreativeProfit(ctx context.Context, profit *gatewayhttp.PikewayProfit, run creative.CreativeRun) context.Context {
	rate := run.BalanceRateMultiplier
	if len(run.SubscriptionHoldAllocations) > 0 && run.BalanceHoldAmount == 0 {
		rate = run.SubscriptionRateMultiplier
	}
	for _, part := range run.SubscriptionHoldAllocations {
		if part.RateMultiplier > 0 { // a plan's own price; the lowest one must still pay
			rate = min(rate, part.RateMultiplier)
		}
	}
	rules := profit.Rules
	rules.Peak = func(context.Context, int64, time.Time) float64 { return 1 }
	return requeststate.WithProfitGuard(profit.WithQuota(ctx, run.UserID), rules, &routing.Group{ID: run.GroupID}, func(context.Context, *routing.Group) float64 { return rate })
}
