package admission

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
)

// selection.go classifies provider selection failures using model support and
// scheduler rate-limit evidence. An empty provider selection can mean either
// unavailable capacity or a model that the group's configured providers do not
// support. Reporting missing model configuration requires a nonempty provider
// pool as well as absent model support; an empty pool stays a
// temporary-unavailability response. Diagnosis uses the routing model, while
// messages show the client's display model.
//
// A later scheduler error can refine temporary unavailability into rate
// limiting when its diagnostic count is positive. Missing-model diagnosis takes
// precedence over that refinement, because a rate-limit hint cannot establish
// support for an unconfigured model. Unrecognized or invalid diagnostic counts
// retain the prior diagnosis and message.

// Selection problem kinds let protocol adapters distinguish model configuration
// failures from temporary provider capacity and rate-limit failures.
const (
	SelectionUnavailable   SelectionProblemKind = iota // temporary provider unavailability
	SelectionModelNotFound                             // absent configured model support
	SelectionRateLimited                               // exhausted provider rate capacity
)

var (
	// Scheduler diagnostics used to refine a temporary selection failure into a
	// client-facing rate-limit response.
	selectionProviderRateLimitedPattern = regexp.MustCompile(`\brate_limited=(\d+)`)                        // provider-wide limits
	selectionModelRateLimitedPattern    = regexp.MustCompile(`\bmodel_rate_limited=(\d+)`)                  // model cooldowns of any reason
	selectionModelCooldownReasons       = regexp.MustCompile(`\bmodel_rate_limited_reasons=([a-z0-9_:,]+)`) // cooldown count by reason

	// nonRateLimitModelCooldowns lists stored model cooldown reasons that waiting
	// for upstream quota cannot explain. The scheduler counts them together with
	// rate limits, so refinement subtracts them.
	nonRateLimitModelCooldowns = map[string]struct{}{
		provider.ModelNotFoundReason:             {},
		provider.CodexPlanGatedModelReason:       {},
		provider.OpenAIImageCapabilityLossReason: {},
		"temp_unschedulable":                     {},
	}
)

// SelectionProblemKind distinguishes missing model configuration from temporary capacity failures.
type SelectionProblemKind uint8

// SelectionProblem is a protocol-independent classification and message for failed provider selection.
type SelectionProblem struct {
	Kind    SelectionProblemKind // classified selection failure
	Message string               // client-facing error message
	// RetryAfter is the earliest known pool recovery; zero means unknown.
	RetryAfter time.Duration // recovery hint for temporary failures
}

// DiagnoseSelection classifies a failed provider selection using the group's
// support for the routing model. It returns temporary unavailability when the
// diagnoser, group ID, or trimmed routing model is missing. An empty display
// model uses the routing model in client-facing messages.
//
// Missing-model diagnosis requires both a populated provider pool and absent
// model support. This combination distinguishes unsupported configuration from
// a group with no available candidates; all other diagnostic outcomes retain
// temporary unavailability. Platform is passed through so forced-platform entries
// diagnose the same candidate set they attempted to select.
func DiagnoseSelection(ctx context.Context, diag routing.ModelAvailabilityDiagnoser, groupID *int64, routingModel, displayModel, platform string) SelectionProblem {
	fallback := SelectionProblem{Kind: SelectionUnavailable, Message: "Service temporarily unavailable"}
	routingModel = strings.TrimSpace(routingModel)
	displayModel = strings.TrimSpace(displayModel)
	if displayModel == "" {
		displayModel = routingModel
	}
	// Incomplete diagnosis inputs cannot establish missing model configuration,
	// so this failed selection uses the client's temporary-unavailability response.
	if diag == nil || groupID == nil || routingModel == "" {
		return fallback
	}
	result := diag.DiagnoseModelAvailabilityForPlatform(ctx, groupID, routingModel, platform)
	if result.HasProvidersInPool && !result.HasModelSupport {
		return SelectionProblem{Kind: SelectionModelNotFound, Message: fmt.Sprintf("Model %q is not supported by any configured provider in this group", displayModel)}
	}
	fallback.RetryAfter = result.RetryAfter
	return fallback
}

// RefineSelectionFailure refines a temporary selection problem using positive
// rate-limit counts embedded in the scheduler error. A nil error or an existing
// missing-model problem returns the supplied problem unchanged, including its
// display-model message.
//
// Only the final parenthesized diagnostics are read, so a client model name
// cannot supply a count. A provider-wide limit or a model cooldown caused by
// rate limiting produces SelectionRateLimited. Cooldowns for a missing model, a
// plan restriction, a lost capability or an administrator's temporary rule keep
// the supplied diagnosis, as do absent labels, invalid numbers and zero counts.
func RefineSelectionFailure(err error, fallback SelectionProblem) SelectionProblem {
	if err == nil || fallback.Kind == SelectionModelNotFound {
		return fallback
	}
	if !hasEffectiveRateLimit(err.Error()) {
		return fallback
	}
	return SelectionProblem{Kind: SelectionRateLimited, Message: "All available providers are currently rate-limited. Please retry later.", RetryAfter: fallback.RetryAfter}
}

// hasEffectiveRateLimit reports whether scheduler diagnostics contain at least
// one provider that is unavailable because of rate limiting.
func hasEffectiveRateLimit(message string) bool {
	details := strings.ToLower(message)
	if start := strings.LastIndexByte(details, '('); start >= 0 {
		details = details[start:]
	} else if strings.Contains(details, "supporting model:") {
		return false
	}
	if lastSelectionCount(selectionProviderRateLimitedPattern, details) > 0 {
		return true
	}
	limited := lastSelectionCount(selectionModelRateLimitedPattern, details)
	if reasons := selectionModelCooldownReasons.FindStringSubmatch(details); reasons != nil {
		for _, entry := range strings.Split(reasons[1], ",") {
			reason, value, _ := strings.Cut(entry, ":")
			if _, excluded := nonRateLimitModelCooldowns[reason]; !excluded {
				continue
			}
			if count, err := strconv.Atoi(value); err == nil {
				limited -= count
			}
		}
	}
	return limited > 0
}

// lastSelectionCount returns the last count matched by pattern, or zero when no
// representable count exists. The compatible scheduler appends its deduplicated
// total after earlier filter counts, so the last value matches the reasons.
func lastSelectionCount(pattern *regexp.Regexp, details string) int {
	matches := pattern.FindAllStringSubmatch(details, -1)
	if len(matches) == 0 {
		return 0
	}
	count, err := strconv.Atoi(matches[len(matches)-1][1])
	if err != nil {
		return 0
	}
	return count
}
