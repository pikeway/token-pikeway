package provider

import (
	"context"
	"time"
)

// health_cline.go applies Cline limit errors. One key holds two independent
// wallets, so a limit stops only the models of the affected wallet, or only one
// free model, and never the whole provider.

// Cooldowns used when no reset time is known. The next request after a cooldown
// checks the limit again.
const (
	clineLimitRecheck       = time.Hour
	clinePassWeeklyRecheck  = 6 * time.Hour
	clinePassMonthlyRecheck = 24 * time.Hour
	// clinePassLongestReset bounds a reset read from usage data to the longest
	// ClinePass window.
	clinePassLongestReset = 31 * 24 * time.Hour
)

// ClineLimitObservation describes one recognized Cline limit.
type ClineLimitObservation struct {
	Reason     string        // stored cooldown reason
	Model      string        // final model of the failed request; may be empty
	Wallet     string        // affected wallet when the model is unknown
	FreeModel  bool          // the limit covers only Model
	Credits    bool          // prepaid credits are used up
	Window     string        // ClinePass window name; empty when none applies
	ResetAfter time.Duration // stated waiting time; zero when unknown
	Message    string        // sanitized upstream message
}

// ApplyClineLimit stores the cooldown of a recognized limit and reports whether
// it was handled. An unknown scope or a failed write leaves the response to the
// ordinary status rules.
func (s *HealthService) ApplyClineLimit(ctx context.Context, value *Record, observation ClineLimitObservation) bool {
	scope := observation.Model
	if !observation.FreeModel {
		if scope = ClineWalletRateLimitKey(observation.Model); scope == "" {
			scope = observation.Wallet
		}
	}
	if scope == "" {
		return false
	}
	now := s.options.Now()
	cooldown := clineLimitRecheck
	switch {
	case observation.Credits:
		cooldown = BalanceCooldownDuration(s.options.UsageMonitorIntervalMinutes)
	case observation.ResetAfter > 0:
		cooldown = observation.ResetAfter
	case observation.Window != "" && scope == ClinePassRateLimitKey:
		cooldown = clinePassCooldown(value, observation.Window, now)
	}
	until, reason := now.Add(cooldown), observation.Reason+suffixed(observation.Message)
	if err := s.providerRepo.SetModelRateLimit(ctx, value.ID, scope, until, reason); err != nil {
		s.options.Warn("cline_limit_set_failed", "provider_id", value.ID, "scope", scope, "error", err)
		return false
	}
	SetModelRateLimitSnapshot(value, scope, until, reason, now)
	s.options.Info("cline_limit", "provider_id", value.ID, "scope", scope, "reason", observation.Reason, "until", until.UTC())
	return true
}

// clinePassCooldown waits for the window's reset in the latest usage reading,
// or for a period that suits the window's length.
func clinePassCooldown(value *Record, window string, now time.Time) time.Duration {
	if snapshot := ValidUsageMonitorSnapshot(value); snapshot != nil {
		for _, limit := range snapshot.Limits {
			if limit.Name != window || limit.ResetAt == nil {
				continue
			}
			if wait := limit.ResetAt.Sub(now); wait > 0 && wait <= clinePassLongestReset {
				return wait
			}
		}
	}
	switch window {
	case "monthly":
		return clinePassMonthlyRecheck
	case "7d":
		return clinePassWeeklyRecheck
	default:
		return clineLimitRecheck
	}
}
