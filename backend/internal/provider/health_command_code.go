package provider

import (
	"context"
	"strings"
	"time"
)

// health_command_code.go applies Command Code usage errors. A full window and a
// spending limit end by themselves, so neither counts toward disabling the
// provider.

// commandCodeSpendRecheck bounds an account-wide spending pause, because an
// administrator of the organization can raise the limit at any time.
const commandCodeSpendRecheck = time.Hour

// CommandCodeLimitObservation describes one recognized Command Code limit.
type CommandCodeLimitObservation struct {
	Window     bool          // a rolling usage window is full
	Spend      bool          // the organization's spending limit
	Model      string        // limited model; empty means the whole account
	ResetAfter time.Duration // stated waiting time; zero when unknown
	Reason     string        // stored pause reason
	Message    string        // sanitized upstream message
}

// ApplyCommandCodeLimit pauses the provider, or one model for a spending limit
// of that model. handled is false when the ordinary rules should decide, and
// stop reports whether the whole provider was paused.
func (s *HealthService) ApplyCommandCodeLimit(ctx context.Context, value *Record, observation CommandCodeLimitObservation) (handled, stop bool) {
	now := s.options.Now()
	var reset *time.Time
	if observation.ResetAfter > 0 {
		reset = new(now.Add(observation.ResetAfter))
	}
	switch {
	case observation.Spend && observation.Model != "":
		if reset == nil {
			cooldown, enabled := s.Fallback429Cooldown(ctx, value)
			if !enabled {
				return true, false
			}
			reset = new(now.Add(cooldown))
		}
		if err := s.providerRepo.SetModelRateLimit(ctx, value.ID, observation.Model, *reset, observation.Reason); err != nil {
			s.options.Warn("command_code_spend_limit_set_failed", "provider_id", value.ID, "model", observation.Model, "error", err)
		}
		return true, false
	case observation.Spend:
		until := now.Add(commandCodeSpendRecheck)
		if reset != nil && reset.Before(until) {
			until = *reset
		}
		s.pauseCommandCode(ctx, value, until, observation.Reason, observation.Reason+suffixed(observation.Message))
		return true, true
	case observation.Window:
		if reset == nil {
			reset = CodingPlanQuotaSnapshotReset(value, now)
		}
		if reset == nil {
			return false, false
		}
		// The usage monitor lifts this exact reason once purchased credits
		// replace the plan's windows.
		s.pauseCommandCode(ctx, value, *reset, observation.Reason, UsageWindowReason(UsageMonitorIdentityFingerprint(value)))
		return true, true
	default:
		s.ApplyInsufficientBalance(ctx, value, observation.Message)
		return true, true
	}
}

// pauseCommandCode publishes and stores one account pause.
func (s *HealthService) pauseCommandCode(ctx context.Context, value *Record, until time.Time, kind, reason string) {
	s.notifyProviderSchedulingBlocked(value, until, kind)
	if err := s.providerRepo.SetTempUnschedulable(ctx, value.ID, until, reason); err != nil {
		s.options.Warn("command_code_pause_failed", "provider_id", value.ID, "reason", kind, "error", err)
		return
	}
	s.options.Info("command_code_paused", "provider_id", value.ID, "reason", kind, "until", until.UTC())
}

// suffixed prepares a message for appending to a reason.
func suffixed(message string) string {
	if message = strings.TrimSpace(message); message == "" {
		return ""
	}
	return ": " + message
}
