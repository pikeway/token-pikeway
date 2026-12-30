package provider

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikeway_model_cooldown_diagnostics_test.go checks shared-scope precedence and
// confirms that diagnostic reads leave model admission unchanged.
func TestPikewayModelCooldownLongestScope(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	record := &providercore.Record{Platform: capability.PlatformAnthropic, Now: func() time.Time { return now }}
	model := "claude-fable-5-2"
	providercore.SetModelRateLimitSnapshot(record, model, now.Add(time.Minute), providercore.ModelNotFoundReason, now)
	providercore.SetModelRateLimitSnapshot(record, providercore.AnthropicFableRateLimitKey, now.Add(time.Hour), providercore.AnthropicFableCreditsReason, now)
	policy := ModelPolicy{Record: record}
	before := policy.AllowsModel(t.Context(), model)
	diagnostic := policy.PikewayModelCooldownDiagnostic(t.Context(), model)
	require.Equal(t, providercore.AnthropicFableRateLimitKey, diagnostic.Scope)
	require.Equal(t, providercore.AnthropicFableCreditsReason, diagnostic.Reason)
	require.Equal(t, time.Hour, diagnostic.Remaining)
	require.Equal(t, before, policy.AllowsModel(t.Context(), model))
	require.False(t, before)
}
