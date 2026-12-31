package selection

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/egress"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/accessview"
	schedulercore "github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// TestSelectionReason_ExplainsProvider walks one group through the situations an
// administrator has to tell apart in the usage records.
func TestSelectionReason_ExplainsProvider(t *testing.T) {
	const child = `{"session_id":"child-1","parent_session_id":"parent-1"}`
	tests := map[string]struct {
		hash     string
		bound    int64 // binding of the session before selection
		excluded int64 // provider given up earlier in the request
		pin      int64 // same-provider retry
		parent   bool  // the parent was served before
		provider int64
		reason   string
	}{
		"new session":       {hash: "child", provider: familyPoolProvider, reason: gatewayprovider.SelectedForNewSession},
		"no session":        {provider: familyPoolProvider, reason: gatewayprovider.SelectedWithoutSession},
		"sticky":            {hash: "child", bound: familyParentProvider, provider: familyParentProvider, reason: gatewayprovider.SelectedBySticky},
		"parent":            {hash: "child", parent: true, provider: familyParentProvider, reason: gatewayprovider.SelectedByParent},
		"failover":          {hash: "child", bound: familyPoolProvider, excluded: familyPoolProvider, provider: familyParentProvider, reason: gatewayprovider.SelectedByFailover},
		"unusable binding":  {hash: "child", bound: 39199, provider: familyPoolProvider, reason: gatewayprovider.SelectedByRebinding},
		"same provider try": {hash: "child", bound: familyPoolProvider, pin: familyPoolProvider, provider: familyPoolProvider},
	}
	for _, mode := range []accessview.GroupSchedulerType{accessview.GroupSchedulerTypeBasic, accessview.GroupSchedulerTypeAdvanced} {
		for name, test := range tests {
			t.Run(string(mode)+"/"+name, func(t *testing.T) {
				s := newFamilyScenario(mode, "true", false)
				if test.parent {
					require.NoError(t, s.selector.RememberSessionFamily(s.request(7, `{"session_id":"parent-1"}`), &s.groupID, familyParentProvider))
				}
				if test.bound > 0 {
					s.cache.sessionBindings["openai:child"] = test.bound
				}
				var excluded map[int64]struct{}
				if test.excluded > 0 {
					excluded = map[int64]struct{}{test.excluded: {}}
				}
				ctx := schedulercore.WithRetryProvider(s.request(7, child), test.pin)
				selection, _, err := s.selector.SelectProviderWithScheduler(ctx, &s.groupID, "", test.hash, "gpt-5.6", excluded, egress.OpenAIUpstreamTransportAny, false)
				require.NoError(t, err)
				require.Equal(t, test.provider, selection.Provider.Record.ID)
				require.Equal(t, test.reason, selection.SessionReason)
			})
		}
	}
}

// TestSelectionReason_NamesResponseOwnerAndGuardian covers the two layers that
// choose before the session's own binding is considered.
func TestSelectionReason_NamesResponseOwnerAndGuardian(t *testing.T) {
	ctx := context.WithValue(context.Background(), candidatePolicyKey{}, candidatePolicy{stickyID: 1})
	for want, decision := range map[string]schedulercore.PlatformDecision{
		gatewayprovider.SelectedByPreviousResponse: {Layer: schedulercore.OpenAIProviderScheduleLayerPreviousResponse},
		gatewayprovider.SelectedByGuardianParent:   {Layer: schedulercore.OpenAIProviderScheduleLayerGuardianParent, StickySessionHit: true},
		gatewayprovider.SelectedBySticky:           {Layer: schedulercore.OpenAIProviderScheduleLayerLoadBalance},
	} {
		require.Equal(t, want, sessionSelectionReason(ctx, "s", decision, 1, nil))
	}
	weighted := schedulercore.PlatformDecision{Layer: schedulercore.OpenAIProviderScheduleLayerLoadBalance, StickyPreviousHit: true}
	require.Equal(t, gatewayprovider.SelectedByPreviousResponse, sessionSelectionReason(ctx, "s", weighted, 1, nil))
}
