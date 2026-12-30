package provider

import (
	"context"
	"net/http"
	"strings"

	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream/openai"
)

// pikeway_openai_capacity.go gives explicit model overload rules precedence
// over request-local capacity recovery without installing provider-wide blocks.

// pikewayCapacityDecision returns nil for other platforms and failures. OpenAI
// capacity remains request-local unless the first matching rule explicitly
// names model scope and the caller supplies the actual upstream model. A failed
// model write still vetoes reuse for this request, without widening the scope.
func (s *OpenAIResponseHealth) pikewayCapacityDecision(ctx context.Context, value *providercore.Record, status int, body []byte, model string) *providercore.UpstreamErrorDecision {
	if value == nil || value.Platform != capability.PlatformOpenAI || !openai.IsOpenAIRequestScopedCapacityShed("", body) {
		return nil
	}
	decision := &providercore.UpstreamErrorDecision{Policy: providercore.ErrorPolicyNone}
	model = strings.TrimSpace(model)
	if s == nil || s.Health == nil || s.Health.Core == nil || model == "" {
		return decision
	}
	ruleBody := openai.CapacityRuleBody(body)
	matches := providercore.MatchTempUnschedulableRules(value, status, ruleBody)
	if len(matches) == 0 || matches[0].Rule.Scope != providercore.TempUnschedScopeModel {
		return decision
	}
	match := matches[0]
	stateCtx, cancel := ProviderStateContext(ctx)
	defer cancel()
	if s.Health.Core.TriggerTempUnschedulable(stateCtx, providercore.CloneRecord(value), match.Rule, match.RuleIndex, status, match.MatchedKeyword, ruleBody, model) {
		decision.Policy = providercore.ErrorPolicyTempUnscheduled
		decision.StopScheduling = true
	}
	return decision
}

// pikewaySuppressDefaultRateLimit keeps burst-only stream suppression from
// discarding explicit quota exhaustion and its finite fallback cooldown.
func pikewaySuppressDefaultRateLimit(value *providercore.Record, status int, body []byte, suppress bool) bool {
	return suppress && !(value != nil && value.Platform == capability.PlatformOpenAI && status == http.StatusTooManyRequests && openai.IsUsageLimitReachedError(body))
}

func pikewayFirstCanonicalModel(models []string) string {
	if len(models) == 0 {
		return ""
	}
	return strings.TrimSpace(models[0])
}
