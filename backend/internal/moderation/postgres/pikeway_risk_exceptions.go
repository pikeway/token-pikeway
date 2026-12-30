package postgres

import (
	"context"
	"fmt"

	"github.com/TokenFlux/TokenRouter/internal/moderation"
)

// pikeway_risk_exceptions.go stores permanent Cyber evidence-only attribution
// within the owning warning transaction, independently of later configuration.

func pikewaySaveCyberRiskEvidence(ctx context.Context, q sqlQueryRower, warning *moderation.ContentModerationCyberWarning) error {
	if !warning.RiskLogOnly {
		return nil
	}
	warning.ViolationCount, warning.AutoBanned, warning.EmailSent = 0, false, false
	_, err := q.ExecContext(ctx, `UPDATE content_moderation_cyber_warnings
SET risk_log_only = TRUE, violation_count = 0, auto_banned = FALSE, email_sent = FALSE WHERE id = $1`, warning.ID)
	if err != nil {
		return fmt.Errorf("mark local risk exception evidence: %w", err)
	}
	return nil
}
