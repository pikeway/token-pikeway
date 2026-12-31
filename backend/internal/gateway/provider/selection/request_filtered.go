package selection

import (
	"context"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// request_filtered.go pre-excludes ineligible group members before the single
// filtered alternate-host selection so non-pool or same-host providers never
// trigger repeated scheduler passes.

// PrepareOpenAIRequestFilteredRetry inspects the group's schedulable OpenAI
// candidates and records exclusions for accounts on the source host, non-trusted
// hosts, ineligible pool routes, or already excluded providers. It returns true
// only when at least one different trusted host with eligible membership and
// Responses text capability remains outside excluded.
func (s *Compatible) PrepareOpenAIRequestFilteredRetry(ctx context.Context, groupID *int64, model, sourceHost string, trustedHosts []string, excluded map[int64]struct{}) bool {
	if s == nil || groupID == nil || *groupID <= 0 || sourceHost == "" || len(trustedHosts) == 0 {
		return false
	}
	candidates, err := s.listSchedulableProviders(ctx, groupID, capability.PlatformOpenAI)
	if err != nil {
		return false
	}
	found := false
	for i := range candidates {
		candidate := &candidates[i]
		host := gatewayprovider.OpenAIRequestFilteredHost(candidate, trustedHosts)
		eligible := host != "" && host != sourceHost &&
			s.openAIProviderMatchesSchedulingGroup(candidate, groupID) &&
			CompatibleEligibilityReason(ctx, candidate, capability.PlatformOpenAI, model, false, providercore.OpenAIEndpointCapabilityResponses) == ""
		_, alreadyExcluded := excluded[candidate.Record.ID]
		if !eligible || alreadyExcluded {
			if excluded != nil {
				excluded[candidate.Record.ID] = struct{}{}
			}
			continue
		}
		found = true
	}
	return found
}
