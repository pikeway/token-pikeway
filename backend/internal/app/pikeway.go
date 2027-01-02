package app

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	"github.com/gin-gonic/gin"
	"github.com/google/wire"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/app/lifecycle"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	"github.com/TokenFlux/TokenRouter/internal/idempotency"
	redisinfra "github.com/TokenFlux/TokenRouter/internal/infra/redis"
	"github.com/TokenFlux/TokenRouter/internal/moderation"
	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	pikewayhttp "github.com/TokenFlux/TokenRouter/internal/pikeway/httpapi"
	pikewaypostgres "github.com/TokenFlux/TokenRouter/internal/pikeway/postgres"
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
	providePikewayConversationLog,
	pikewayhttp.NewConversationHandler,
	providePikewayClaudeReset,
	pikewayhttp.NewClaudeResetHandler,
	providePikewayAntigravityGate,
	pikewayhttp.NewAntigravityGateHandler,
	providePikewayProfitControl,
	pikewayhttp.NewProfitControlHandler,
	providePikewayProfit,
	pikewaypostgres.NewPlatformQuotaStore,
	wire.Bind(new(pikeway.PlatformQuotaStore), new(*pikewaypostgres.PlatformQuotaStore)),
	pikeway.NewPlatformQuotaService,
	pikewayhttp.NewPlatformQuotaHandler,
	providePikewayCodexAutoReset,
	providePikewayClientVersion,
	pikewayhttp.NewClientVersionHandler,
	pikeway.NewLoopGuardService,
	pikewayhttp.NewLoopGuardHandler,
	wire.Struct(new(pikewayGatewayHooks), "*"),
)

// pikewayGatewayHooks are the features that take part in every gateway request.
type pikewayGatewayHooks struct {
	Conversations   *pikeway.ConversationLog
	AntigravityGate *pikeway.AntigravityGateService
	CodexAutoReset  *pikeway.CodexAutoReset // no hook; asking for it starts the job
	Profit          *gatewayhttp.PikewayProfit
	LoopGuard       *pikeway.LoopGuardService
}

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

// providePikewayConversationLog stops after requests have finished, so the last
// replies are still written.
func providePikewayConversationLog(db *sql.DB, store *settings.Store, manager *lifecycle.Manager) *pikeway.ConversationLog {
	log := pikeway.NewConversationLog(pikewaypostgres.NewConversationStore(db), store)
	manager.Register(lifecycle.Hook{Name: "PikewayConversationLog", StartOrder: 985, StopOrder: shutdownStageUsageRecords, Start: log.Start, Stop: log.Stop})
	return log
}

// conversationMiddleware wraps next, the ops logger every gateway route
// already uses, so no route table has to change.
func (h *pikewayGatewayHooks) conversationMiddleware(next gin.HandlerFunc) gin.HandlerFunc {
	if h == nil {
		return next
	}
	record := pikewayhttp.ConversationMiddleware(h.Conversations, func(c *gin.Context) int64 {
		id, _ := gatewayhttp.GetOpsProviderID(c)
		return id
	}, next)
	return func(c *gin.Context) {
		gatewayhttp.SetPikewayCapture(c, capturePikewayConversation)
		record(c)
	}
}

func capturePikewayConversation(c *gin.Context, input moderation.ContentModerationCheckInput) {
	r := pikewayhttp.CapturedRequest{
		RequestID: input.RequestID, UserID: input.UserID, APIKeyID: input.APIKeyID,
		Protocol: input.Protocol, Model: input.Model, Body: input.Body,
	}
	if input.GroupID != nil {
		r.GroupID = *input.GroupID
	}
	pikewayhttp.CaptureConversation(c, r)
}

func providePikewayClaudeReset(
	providers *providerpostgres.ProviderStore, tokens *provider.ClaudeTokenSource,
	coordinator *idempotency.IdempotencyCoordinator, records idempotency.IdempotencyRepository, locks *redisinfra.LeaderLock,
) *pikeway.ClaudeResetService {
	return pikeway.NewClaudeResetService(providers, tokens.GetAccessToken, anthropic.SendOAuthRequest, coordinator, records, locks)
}

func providePikewayAntigravityGate(groups *routingpostgres.GroupStore, store *settings.Store) *pikeway.AntigravityGateService {
	return pikeway.NewAntigravityGateService(groups, store)
}

// groupChecks puts the Antigravity gate and the margin rule in front of next, a
// group assignment guard.
func (h *pikewayGatewayHooks) groupChecks(next gin.HandlerFunc) gin.HandlerFunc {
	if h == nil {
		return next
	}
	if h.Profit != nil {
		next = h.Profit.Middleware(next)
	}
	return gatewayhttp.PikewayAntigravityGate(h.AntigravityGate.Mode, next)
}

// providePikewayCodexAutoReset has its own reset actions; the manual button's
// belong to its HTTP handler.
func providePikewayCodexAutoReset(providers *providerpostgres.ProviderStore, quota *provider.OpenAIQuotaService, recovery *provider.RecoveryService, admin *provider.Admin, manager *lifecycle.Manager) *pikeway.CodexAutoReset {
	job := pikeway.NewCodexAutoReset(providers, quota, provider.NewOpenAIQuotaActions(quota, recovery, admin, slog.Warn))
	manager.Register(lifecycle.Hook{Name: "PikewayCodexAutoReset", StartOrder: 981, StopOrder: shutdownStageProducers, Start: job.Start, Stop: job.Stop})
	return job
}

// stopLoops returns the switch of the gateway's loop checks, or nil without Pikeway.
func (h *pikewayGatewayHooks) stopLoops() func(context.Context) bool {
	if h == nil || h.LoopGuard == nil {
		return nil
	}
	return h.LoopGuard.Enabled
}
