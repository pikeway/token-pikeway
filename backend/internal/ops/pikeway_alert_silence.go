package ops

import (
	"context"

	infraerrors "github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
)

// pikeway_alert_silence.go derives silence scope from its persisted rule,
// including rules without platform filters, rather than trusting supplied scope.

func (s *OpsService) pikewaySilenceScope(ctx context.Context, input *OpsAlertSilence) (*OpsAlertSilence, error) {
	rules, err := s.opsRepo.ListAlertRules(ctx)
	if err != nil {
		return nil, err
	}
	for _, rule := range rules {
		if rule != nil && rule.ID == input.RuleID {
			copy := *input
			copy.Platform, copy.GroupID, copy.Region = parseOpsAlertRuleScope(rule.Filters)
			return &copy, nil
		}
	}
	return nil, infraerrors.NotFound("ALERT_RULE_NOT_FOUND", "alert rule not found")
}
