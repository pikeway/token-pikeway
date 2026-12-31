package provider

import (
	"context"

	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream/cline"
	"github.com/TokenFlux/TokenRouter/internal/upstream/commandcode"
)

// aggregator_limits.go passes the account limits of model aggregators to the
// health service. These services report used-up wallets and windows with
// ordinary error statuses, whose default rules would count toward disabling
// the provider or pause models that another wallet still serves.

// observeAggregatorLimit handles a recognized limit. handled is false for other
// platforms and unrecognized errors.
func (s *UpstreamHealth) observeAggregatorLimit(ctx context.Context, value *provider.Record, observation HealthObservation, message string) (handled, stop bool) {
	switch value.Platform {
	case capability.PlatformCline:
		limit := cline.ClassifyLimit(observation.Status, observation.Body)
		if limit.Kind == cline.LimitNone {
			return false, false
		}
		wallet := provider.ClinePassRateLimitKey
		switch limit.Kind {
		case cline.LimitCredits, cline.LimitSpend:
			wallet = provider.ClineCreditsRateLimitKey
		case cline.LimitFreeModel:
			wallet = ""
		}
		return s.Core.ApplyClineLimit(ctx, value, provider.ClineLimitObservation{
			Reason: string(limit.Kind), Model: s.observedModelKey(value, observation), Wallet: wallet,
			FreeModel: limit.Kind == cline.LimitFreeModel, Credits: limit.Kind == cline.LimitCredits,
			Window: limit.Window, ResetAfter: limit.ResetAfter, Message: message,
		}), false
	case capability.PlatformCommandCode:
		limit := commandcode.ClassifyLimit(observation.Body)
		if limit.Kind == commandcode.LimitNone {
			return false, false
		}
		model := ""
		if limit.OneModel {
			model = s.observedModelKey(value, observation)
		}
		return s.Core.ApplyCommandCodeLimit(ctx, value, provider.CommandCodeLimitObservation{
			Window: limit.Kind == commandcode.LimitWindow, Spend: limit.Kind == commandcode.LimitSpend,
			Model: model, ResetAfter: limit.ResetAfter, Reason: string(limit.Kind), Message: message,
		})
	}
	return false, false
}

// observedModelKey returns the cooldown key of the failed model, or empty when
// the caller did not supply a model.
func (s *UpstreamHealth) observedModelKey(value *provider.Record, observation HealthObservation) string {
	if !observation.ModelProvided || s.Models == nil {
		return ""
	}
	return s.Models.LimitKeyForEffort(value, observation.Model, observation.Effort, observation.Thinking)
}
