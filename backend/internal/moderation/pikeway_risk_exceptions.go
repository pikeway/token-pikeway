package moderation

import (
	"context"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	infraerrors "github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// pikeway_risk_exceptions.go preserves local risk evidence while exempting
// authenticated actors from local admission blocks, automatic penalties and mail.

const PikewayRiskLogOnly = "risk_control_log_only"

type PikewayRiskExceptionConfig struct {
	CyberPolicyUserAllowlist string `json:"cyber_policy_user_allowlist"`
	users                    map[int64]struct{}
}

type PikewayRiskExceptionInput struct {
	CyberPolicyUserAllowlist *string `json:"cyber_policy_user_allowlist"`
}

type PikewayRiskEvidence struct {
	RiskLogOnly bool `json:"risk_log_only"`
}

type pikewayRiskAdmission struct {
	riskLogOnly bool
}

func (cfg *ContentModerationConfig) pikewayCompileRiskExceptions() {
	cfg.users, _ = pikeway.ParseRiskExceptionUsers(cfg.CyberPolicyUserAllowlist)
}

func (cfg *ContentModerationConfig) pikewayRiskException(userID int64) bool {
	if cfg == nil || userID <= 0 {
		return false
	}
	_, ok := cfg.users[userID]
	return ok
}

func (cfg *ContentModerationConfig) pikewayUpdateRiskExceptions(input UpdateContentModerationConfigInput) error {
	if input.CyberPolicyUserAllowlist == nil {
		return nil
	}
	users, err := pikeway.ParseRiskExceptionUsers(*input.CyberPolicyUserAllowlist)
	if err != nil {
		return infraerrors.BadRequest("INVALID_RISK_USER_EXCEPTIONS", err.Error())
	}
	cfg.CyberPolicyUserAllowlist, cfg.users = *input.CyberPolicyUserAllowlist, users
	return nil
}

// PikewayRiskException only changes site-owned policy. It never grants upstream
// authorization, changes a provider refusal or authorizes another attempt.
// @project-doc docs/domains/content_moderation.md#pikeway_user_exceptions
func (s *ContentModerationService) PikewayRiskException(ctx context.Context, userID int64) bool {
	if s == nil || s.settingRepo == nil || userID <= 0 {
		return false
	}
	snapshot, err := s.loadRuntimeSnapshot(ctx)
	return err == nil && snapshot != nil && snapshot.config.pikewayRiskException(userID)
}

func (input *ContentModerationCheckInput) pikewayCaptureRisk(cfg *ContentModerationConfig) bool {
	input.riskLogOnly = cfg.pikewayRiskException(input.UserID)
	return input.riskLogOnly
}

func pikewayRiskDecision(exempt bool, decision **ContentModerationDecision) {
	if !exempt || *decision == nil {
		return
	}
	out := *decision
	out.Allowed, out.Blocked = true, false
	out.Message, out.StatusCode, out.Action = "", 0, ContentModerationActionAllow
}

func pikewayRiskLog(input ContentModerationCheckInput, log *ContentModerationLog) {
	if input.riskLogOnly {
		log.Mode = PikewayRiskLogOnly
	}
}

func pikewayRiskEffects(log *ContentModerationLog, recordHash, sideEffects bool) (bool, bool) {
	if log.Mode == PikewayRiskLogOnly {
		return false, false
	}
	return recordHash, sideEffects
}

func pikewayRiskMetric(input ContentModerationCheckInput, action string) string {
	if input.riskLogOnly && action != ContentModerationActionError && action != ContentModerationActionIncomplete {
		return ContentModerationActionAllow
	}
	return action
}
