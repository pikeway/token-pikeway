package app

import (
	"context"
	"fmt"

	"github.com/google/wire"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/app/lifecycle"
	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	pikewayhttp "github.com/TokenFlux/TokenRouter/internal/pikeway/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	providerpostgres "github.com/TokenFlux/TokenRouter/internal/provider/postgres"
	routingpostgres "github.com/TokenFlux/TokenRouter/internal/routing/postgres"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
	"github.com/TokenFlux/TokenRouter/internal/settings"
	"github.com/TokenFlux/TokenRouter/internal/upstream/anthropic"
	usagepostgres "github.com/TokenFlux/TokenRouter/internal/usage/postgres"
)

// pikeway.go is a Pikeway addition: it assembles the features in internal/pikeway.

// pikewayAssemblyProviders supplies Pikeway's services and handlers.
var pikewayAssemblyProviders = wire.NewSet(
	providePikewayClaudePlan,
	providePikewayPoolStatus,
	pikewayhttp.NewPoolStatusHandler,
)

// providePikewayPoolStatus takes the plan sync because the page shows the plan:
// asking for the page also starts the sync.
func providePikewayPoolStatus(
	providers *providerpostgres.ProviderStore, groups *routingpostgres.GroupStore, store *settings.Store,
	keys *apikey.APIKeyService, concurrency *scheduler.ConcurrencyService, usage *usagepostgres.Store,
	queries *provider.OAuthUsageService, tasks *lifecycle.Tasks, _ *pikeway.ClaudePlanSync,
) *pikeway.PoolStatusService {
	return pikeway.NewPoolStatusService(providers, groups, store, keys, concurrency, usage, queries, tasks.Go)
}

// providePikewayClaudePlan reads plans with each provider's own token and proxy.
func providePikewayClaudePlan(providers *providerpostgres.ProviderStore, tokens *provider.ClaudeTokenSource, manager *lifecycle.Manager) *pikeway.ClaudePlanSync {
	plans := pikeway.NewClaudePlanSync(providers, func(ctx context.Context, p *provider.Record) (string, string, error) {
		proxy := ""
		if p.ProxyID != nil {
			if p.Proxy == nil {
				return "", "", fmt.Errorf("proxy not loaded") // never fall back to this server's address
			}
			proxy = p.Proxy.URL()
		}
		token, err := tokens.GetAccessToken(ctx, p)
		if err != nil {
			return "", "", fmt.Errorf("access token: %w", err)
		}
		return anthropic.FetchProfilePlan(ctx, token, proxy)
	})
	manager.Register(lifecycle.Hook{Name: "PikewayClaudePlan", StartOrder: 980, StopOrder: shutdownStageProducers, Start: plans.Start, Stop: plans.Stop})
	return plans
}
