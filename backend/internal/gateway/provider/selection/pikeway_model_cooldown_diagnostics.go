package selection

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry/logging"
)

// pikeway_model_cooldown_diagnostics.go attaches bounded stored-cooldown reasons
// to selection failures. Compatible callbacks retain their original rejection
// tokens; the request-local collector counts each rejected provider once.

type pikewayCooldownFailureStats struct {
	ModelRateLimitedReasons map[string]int
}

type pikewayCompatibleCooldowns struct {
	mu      sync.Mutex
	reasons map[int64]string
}

func (s *selectionFailureStats) pikewayObserveCooldown(ctx context.Context, value *gatewayprovider.ExecutionProvider, model string) {
	if s.ModelRateLimitedReasons == nil {
		s.ModelRateLimitedReasons = map[string]int{}
	}
	diagnostic := gatewayprovider.ExecutionModelPolicy(value).PikewayModelCooldownDiagnostic(ctx, model)
	s.ModelRateLimitedReasons[diagnostic.Reason]++
}

func pikewayCooldownReasonSummary(reasons map[string]int) string {
	keys := make([]string, 0, len(reasons))
	for key, count := range reasons {
		if count > 0 {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	values := make([]string, 0, len(keys))
	for _, key := range keys {
		values = append(values, fmt.Sprintf("%s:%d", key, reasons[key]))
	}
	if len(values) == 0 {
		return ""
	}
	return " model_rate_limited_reasons=" + strings.Join(values, ",")
}

func pikewayCooldownDetail(ctx context.Context, value *gatewayprovider.ExecutionProvider, model string) string {
	d := gatewayprovider.ExecutionModelPolicy(value).PikewayModelCooldownDiagnostic(ctx, model)
	return fmt.Sprintf("remaining=%s reason=%s", d.Remaining.Truncate(time.Second), d.Reason)
}

func pikewayLogSelectionFailure(ctx context.Context, groupID *int64, sessionHash, requestedModel, platform string, stats selectionFailureStats) {
	logging.LegacyPrintf("service.gateway",
		"[SelectProviderDetailed] request_id=%s group_id=%v model=%s platform=%s session=%s %s sample_platform_filtered=%v sample_client_restricted=%v sample_model_unsupported=%v sample_model_rate_limited=%v",
		telemetry.RequestIDValue(ctx), derefGroupID(groupID), requestedModel, platform, shortSessionHash(sessionHash),
		summarizeSelectionFailureStats(stats), stats.SamplePlatformIDs, stats.SampleClientRestrictedIDs, stats.SampleMappingIDs, stats.SampleRateLimitIDs)
}

func (d *pikewayCompatibleCooldowns) observe(ctx context.Context, value *gatewayprovider.ExecutionProvider, model, reason string) string {
	if value == nil || model == "" {
		return reason
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.reasons == nil {
		d.reasons = map[int64]string{}
	}
	if reason != "model_rate_limited" {
		delete(d.reasons, value.Record.ID)
		return reason
	}
	observation := gatewayprovider.ExecutionModelPolicy(value).PikewayModelCooldownDiagnostic(ctx, model)
	d.reasons[value.Record.ID] = observation.Reason
	return reason
}

func (d *pikewayCompatibleCooldowns) observeCompatible(ctx context.Context, value *gatewayprovider.ExecutionProvider, model string, check func() (bool, string)) (bool, string) {
	ok, reason := check()
	d.observe(ctx, value, model, reason)
	return ok, reason
}

func (d *pikewayCompatibleCooldowns) summary(ctx context.Context, details string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	reasons := map[string]int{}
	for _, reason := range d.reasons {
		reasons[reason]++
	}
	suffix := pikewayCooldownReasonSummary(reasons)
	if suffix == "" {
		return details
	}
	logging.LegacyPrintf("service.gateway", "[SelectProviderDetailed] request_id=%s model_rate_limited=%d%s", telemetry.RequestIDValue(ctx), len(d.reasons), suffix)
	// The aggregate token stays available to existing no-provider error classifiers.
	return details + fmt.Sprintf(" model_rate_limited=%d", len(d.reasons)) + suffix
}
