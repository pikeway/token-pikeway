package selection

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikeway_model_cooldown_diagnostics_test.go covers bounded reason breakdowns,
// longest shared scope, legacy totals, and per-provider compatible deduplication.
func TestPikewaySelectionCooldownBreakdown(t *testing.T) {
	now := time.Now()
	makeProvider := func(id int64, reason string) gatewayprovider.ExecutionProvider {
		record := providercore.Record{ID: id, Platform: capability.PlatformOpenAI, Status: "active", Schedulable: true, Now: func() time.Time { return now }, Credentials: map[string]any{"model_whitelist": []string{"*"}}}
		providercore.SetModelRateLimitSnapshot(&record, "gpt-5.4", now.Add(time.Hour), reason, now)
		return gatewayprovider.ExecutionProvider{Record: record}
	}
	providers := []gatewayprovider.ExecutionProvider{makeProvider(1, providercore.ModelNotFoundReason), makeProvider(2, providercore.OpenAIImageRateLimitReason), makeProvider(3, "private")}
	ctx := context.WithValue(t.Context(), telemetry.RequestID, "pikeway-cooldown-request")
	service := NewGeneric(GenericDependencies{}, DefaultOptions())
	stats := service.collectSelectionFailureStats(ctx, providers, "gpt-5.4", capability.PlatformOpenAI, nil, false)
	require.Equal(t, 3, stats.ModelRateLimited)
	require.Equal(t, map[string]int{providercore.ModelNotFoundReason: 1, providercore.OpenAIImageRateLimitReason: 1, "other": 1}, stats.ModelRateLimitedReasons)
	summary := summarizeSelectionFailureStats(stats)
	require.Contains(t, summary, "model_rate_limited=3")
	require.Contains(t, summary, "model_rate_limited_reasons=openai_image_rate_limited:1,other:1,upstream_404_model_not_found:1")
	require.NotContains(t, summary, "private")
	require.Equal(t, "total=0 eligible=0 excluded=0 unschedulable=0 platform_filtered=0 model_unsupported=0 model_rate_limited=0", summarizeSelectionFailureStats(selectionFailureStats{}))
	// The request-local compatible collector preserves its original rejection
	// token and counts repeated basic/advanced observations only once per provider.
	collector := &pikewayCompatibleCooldowns{}
	for range 2 {
		require.Equal(t, "model_rate_limited", collector.observe(ctx, &providers[0], "gpt-5.4", "model_rate_limited"))
	}
	require.Equal(t, "model_rate_limited", collector.observe(ctx, &providers[2], "gpt-5.4", "model_rate_limited"))
	details := collector.summary(ctx, "pool=3")
	require.Contains(t, details, "model_rate_limited=2")
	require.Contains(t, details, "other:1")
	require.Equal(t, "", collector.observe(ctx, &providers[0], "gpt-5.4", ""))
	require.Contains(t, collector.summary(ctx, "pool=3"), "model_rate_limited=1")
	diagnosis := service.diagnoseSelectionFailure(ctx, &providers[0], "gpt-5.4", capability.PlatformOpenAI, nil, false)
	require.Contains(t, diagnosis.Detail, "reason="+providercore.ModelNotFoundReason)
	service.logDetailedSelectionFailure(ctx, nil, "session", "gpt-5.4", capability.PlatformOpenAI, providers, nil, false)
}
