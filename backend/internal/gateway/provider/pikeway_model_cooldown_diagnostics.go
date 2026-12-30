package provider

import (
	"context"
	"time"
)

// pikeway_model_cooldown_diagnostics.go reads the longest applicable stored
// cooldown without modifying scheduling or introducing a second scope resolver.

type PikewayModelCooldownDiagnostic struct {
	Scope     string
	Reason    string
	Remaining time.Duration
}

// PikewayModelCooldownDiagnostic selects the longest active window; ties retain
// LimitKeys order. Absent stored observations remain the bounded other reason.
func (p ModelPolicy) PikewayModelCooldownDiagnostic(ctx context.Context, model string) PikewayModelCooldownDiagnostic {
	best := PikewayModelCooldownDiagnostic{Reason: "other"}
	if p.Record == nil {
		return best
	}
	for _, key := range p.LimitKeys(ctx, model) {
		remaining := p.Record.ModelRateLimitRemaining(key)
		if remaining > best.Remaining {
			best = PikewayModelCooldownDiagnostic{Scope: key, Reason: p.Record.PikewayModelCooldownReason(key), Remaining: remaining}
		}
	}
	return best
}
