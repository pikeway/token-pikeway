package requeststate

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/routing"
)

// pikeway_profit.go is a Pikeway addition: the margin rule of a group. A provider
// may serve a request only if its cost multiplier is at most the customer's
// multiplier x (1 - minimum margin - safety buffer).
//
// The guard lives as long as the request. Each group's limit is computed at the
// first selection, with the time the request started, and does not change
// afterwards. A provider that was over the limit once stays refused for the whole
// request, so retries cannot come back to it.

// ProfitLimitMessage is shown to customers and must not tell the numbers.
const ProfitLimitMessage = "No available provider within this group's price limit. Please try again later"

var profitRefusal = Refusal{Message: ProfitLimitMessage}

// profitLimitError keeps the scheduler's error in the chain, so retries end the
// same way as for any other group without a provider.
type profitLimitError struct{ cause error }

// ProfitRules reads what the limit depends on.
type ProfitRules struct {
	// Deduction returns margin + buffer, and false for a group without the rule.
	Deduction func(ctx context.Context, groupID int64) (float64, bool)
	// Peak returns the factor of the group's peak window at a time.
	Peak func(ctx context.Context, groupID int64, at time.Time) float64
	// Cost reads a provider's current cost multiplier; false when it is unknown.
	Cost func(ctx context.Context, providerID int64) (float64, bool)
}

// ProfitRate returns the customer's multiplier in a group without the peak factor.
type ProfitRate func(ctx context.Context, group *routing.Group) float64

type profitGuardKey struct{}

type profitGuard struct {
	rules ProfitRules

	mu     sync.Mutex
	start  time.Time
	group  *routing.Group // authorized group with its current price
	rate   ProfitRate
	groups map[int64]*profitLimit
}

type profitLimit struct {
	on       bool
	limit    float64
	refused  map[int64]float64 // provider ID to cost multiplier
	reported bool
}

func (profitLimitError) Error() string   { return ProfitLimitMessage }
func (e profitLimitError) Unwrap() error { return e.cause }

// WithProfitGuard starts the margin rule for one request.
func WithProfitGuard(ctx context.Context, rules ProfitRules, group *routing.Group, rate ProfitRate) context.Context {
	return context.WithValue(ctx, profitGuardKey{}, &profitGuard{
		rules: rules, start: time.Now(), group: group, rate: rate, groups: map[int64]*profitLimit{},
	})
}

func profitGuardFrom(ctx context.Context) *profitGuard {
	if ctx == nil {
		return nil
	}
	guard, _ := ctx.Value(profitGuardKey{}).(*profitGuard)
	return guard
}

// ReplaceProfitFunding follows a request that moved to another group. The start
// time, and the limits computed so far, stay.
func ReplaceProfitFunding(ctx context.Context, group *routing.Group, rate ProfitRate) {
	if guard := profitGuardFrom(ctx); guard != nil {
		guard.mu.Lock()
		guard.group, guard.rate = group, rate
		guard.mu.Unlock()
	}
}

// RestartProfitGuard computes the limit anew for the next turn of a long session.
func RestartProfitGuard(ctx context.Context, group *routing.Group, rate ProfitRate) {
	guard := profitGuardFrom(ctx)
	if guard == nil {
		return
	}
	guard.mu.Lock()
	defer guard.mu.Unlock()
	guard.start, guard.group, guard.rate = time.Now(), group, rate
	guard.groups = map[int64]*profitLimit{}
	guard.resolve(ctx)
}

// current returns the group being served; the caller holds mu.
func (g *profitGuard) current(ctx context.Context) *routing.Group {
	group := RoutingStateFromContext(ctx).group
	if group == nil || g.group != nil && g.group.ID == group.ID {
		return g.group
	}
	return group
}

// resolve returns the limit of the group being served, computing it once; the
// caller holds mu.
func (g *profitGuard) resolve(ctx context.Context) *profitLimit {
	group := g.current(ctx)
	if group == nil || group.ID <= 0 {
		return &profitLimit{}
	}
	if known := g.groups[group.ID]; known != nil {
		return known
	}
	out := &profitLimit{refused: map[int64]float64{}}
	g.groups[group.ID] = out
	deduction, on := g.rules.Deduction(ctx, group.ID)
	if !on {
		return out
	}
	peak := g.rules.Peak(ctx, group.ID, g.start)
	// Peak prices apply to token prices only. Media and tools may be priced either
	// way, so they never raise the limit but a cheaper hour still lowers it.
	if !tokenPriced(ctx) {
		peak = min(peak, 1)
	}
	out.on, out.limit = true, g.rate(ctx, group)*peak*(1-deduction)
	return out
}

func tokenPriced(ctx context.Context) bool {
	source, _ := ClientProtocolFromContext(ctx)
	switch source {
	case protocol.ProtocolAnthropicMessages, protocol.ProtocolOpenAIResponses, protocol.ProtocolResponsesWebSocket, protocol.ProtocolResponsesCompact,
		protocol.ProtocolOpenAIChatCompletions, protocol.ProtocolGeminiGenerateContent, protocol.ProtocolGeminiInteractions, protocol.ProtocolEmbeddings, protocol.ProtocolSystemOne, protocol.ProtocolQoderChat:
		return true
	}
	return false
}

// allows applies the limit; a tiny tolerance absorbs rounding. Costs that are not
// a number are refused.
func (l *profitLimit) allows(providerID int64, cost float64) bool {
	if !l.on {
		return true
	}
	if _, refused := l.refused[providerID]; refused {
		return false
	}
	if cost <= l.limit*(1+1e-9) {
		return true
	}
	l.refused[providerID] = cost
	return false
}

// ProfitAllows decides during selection whether a provider may serve the request.
func ProfitAllows(ctx context.Context, providerID int64, cost float64) bool {
	guard := profitGuardFrom(ctx)
	if guard == nil {
		return true
	}
	guard.mu.Lock()
	defer guard.mu.Unlock()
	return guard.resolve(ctx).allows(providerID, cost)
}

// ProfitStillAllows checks the provider's current cost after its slot was
// acquired, because waiting takes time. Requests that made no selection, such as
// reading the result of an earlier video, have no limit.
func ProfitStillAllows(ctx context.Context, providerID int64) bool {
	guard := profitGuardFrom(ctx)
	if guard == nil {
		return true
	}
	guard.mu.Lock()
	defer guard.mu.Unlock()
	group := guard.current(ctx)
	if group == nil {
		return true
	}
	limit := guard.groups[group.ID]
	if limit == nil || !limit.on {
		return true
	}
	cost, known := guard.rules.Cost(ctx, providerID)
	if !known || limit.allows(providerID, cost) {
		return true // an unreadable cost was already checked during selection
	}
	slog.Warn("group_profit_control_refused_after_wait", "group_id", group.ID, "provider_id", providerID, "cost_multiplier", cost, "limit", limit.limit)
	return false
}

// ProfitRefused tells whether this request refused the provider for its cost.
func ProfitRefused(ctx context.Context, providerID int64) bool {
	return anyProfitLimit(ctx, func(limit *profitLimit) bool {
		_, refused := limit.refused[providerID]
		return refused
	})
}

// ProfitRefusedAny tells whether this request refused any provider for its cost.
func ProfitRefusedAny(ctx context.Context) bool {
	return anyProfitLimit(ctx, func(limit *profitLimit) bool { return len(limit.refused) > 0 })
}

// ProfitExhausted tells whether a selection of this request failed because of the limit.
func ProfitExhausted(ctx context.Context) bool {
	return anyProfitLimit(ctx, func(limit *profitLimit) bool { return limit.reported })
}

func anyProfitLimit(ctx context.Context, match func(*profitLimit) bool) bool {
	guard := profitGuardFrom(ctx)
	if guard == nil {
		return false
	}
	guard.mu.Lock()
	defer guard.mu.Unlock()
	for _, limit := range guard.groups {
		if match(limit) {
			return true
		}
	}
	return false
}

// ProfitSelectionError replaces err, a selection that found no provider, when the
// limit, or the user's platform quota, refused at least one. The original error stays in the chain.
func ProfitSelectionError(ctx context.Context, err error) error {
	if _, known := RefusalFrom(err); err == nil || known {
		return err
	}
	if quota := platformQuotaError(ctx, err); quota != nil {
		return quota
	}
	guard := profitGuardFrom(ctx)
	if guard == nil {
		return err
	}
	guard.mu.Lock()
	defer guard.mu.Unlock()
	limit := guard.resolve(ctx)
	if len(limit.refused) == 0 {
		return err
	}
	if !limit.reported {
		limit.reported = true
		slog.Warn("group_profit_control_no_provider", "group_id", guard.current(ctx).ID, "limit", limit.limit,
			"refused_provider_ids", slices.Sorted(maps.Keys(limit.refused)), "error", err)
	}
	return profitLimitError{cause: err}
}

// IsProfitLimit recognizes the error of ProfitSelectionError.
func IsProfitLimit(err error) bool {
	_, ok := errors.AsType[profitLimitError](err)
	return ok
}
