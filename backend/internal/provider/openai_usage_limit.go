package provider

import (
	"context"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// openai_usage_limit.go persists observed subscription plans. Stored plan
// comparison trims existing text and ignores case, while accepted incoming text
// is retained as supplied. Persistence precedes local credential mutation, but
// a nil-error bulk write is accepted regardless of affected count. Callers keep
// records stable, synchronize local credential sharing, and provide reached
// diagnostics.

// OpenAIPlanWriter applies partial provider credential updates for observed
// account plans.
type OpenAIPlanWriter interface {
	// BulkUpdate applies the supplied partial update to provider identifiers.
	// This plan observer treats nil error as acceptance regardless of affected
	// count, then mutates its caller-owned record locally.
	BulkUpdate(context.Context, []int64, ProviderBulkUpdate) (int64, error)
}

// PersistOpenAIObservedPlan writes observed plan text before changing a
// caller-owned record. Missing repository/record, other platform, or exactly empty input skips work; reached info/warn callbacks are
// required.
//
// Comparison trims current credential text and ignores case against the
// incoming text as supplied. A different input is persisted unchanged through
// BulkUpdate, then copied into local credentials only after nil error;
// affected-row count is ignored, including zero. Storage failure logs and
// leaves the local record unchanged, while accepted writes retain their local
// mutation. Callers synchronize shared credentials and keep the record stable
// through the repository call and diagnostics.
func PersistOpenAIObservedPlan(ctx context.Context, repo OpenAIPlanWriter, provider *Record, planType string, info, warn func(string, ...any)) {
	if repo == nil || provider == nil || provider.Platform != capability.PlatformOpenAI {
		return
	}
	if planType == "" {
		return
	}

	current := strings.TrimSpace(provider.GetCredential("plan_type"))
	if strings.EqualFold(current, planType) {
		return
	}

	// Persist before local credential mutation so a rejected write leaves the
	// caller record unchanged. Nil error accepts even zero affected rows, matching
	// this observer's success criterion rather than proving durable row change.
	if _, err := repo.BulkUpdate(ctx, []int64{provider.ID}, ProviderBulkUpdate{
		Credentials: map[string]any{"plan_type": planType},
	}); err != nil {
		warn("openai_429_plan_type_sync_failed", "provider_id", provider.ID, "plan_type", planType, "error", err)
		return
	}

	if provider.Credentials == nil {
		provider.Credentials = make(map[string]any, 1)
	}
	provider.Credentials["plan_type"] = planType
	info("openai_429_plan_type_synced", "provider_id", provider.ID, "previous_plan_type", current, "plan_type", planType)
}
