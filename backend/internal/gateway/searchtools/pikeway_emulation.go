package searchtools

import (
	"context"

	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikeway_emulation.go keeps OpenAI's native search credentials outside custom
// search interception. Eligibility precedes global and inherited group modes.

// ResolveSearcher admits API-key search emulation through the existing policy
// and returns its manager snapshot. OpenAI OAuth, setup-token, and missing
// credential evidence retain ordinary upstream handling even when the group or
// provider explicitly enables emulation. Other platforms keep their existing
// credential and group policy. No search HTTP call or quota reservation happens
// before this shared gate, so native search cannot consume supplier quota.
// @project-doc docs/domains/search_orchestration.md#search_ownership
func (s *Emulator) ResolveSearcher(ctx context.Context, in PolicyInput) (Searcher, bool) {
	if in.Platform == capability.PlatformOpenAI && in.ProviderType != capability.ProviderTypeAPIKey {
		return nil, false
	}
	return s.resolveSearcher(ctx, in)
}
