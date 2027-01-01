package provider

import (
	"context"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	wire "github.com/TokenFlux/TokenRouter/internal/protocol/openai"
)

// pikeway_codex_reset.go is a Pikeway addition: it uses one chosen reset credit
// of a ChatGPT account. The settings keep Sub2API's names, so they survive an
// import of its accounts.

const (
	PikewayCodexResetEnabledKey     = "auto_reset_credit_enabled"
	PikewayCodexReset5hThresholdKey = "auto_reset_credit_5h_threshold" // 0-1
	PikewayCodexReset7dThresholdKey = "auto_reset_credit_7d_threshold" // 0-1
	PikewayCodexReset5hDisabledKey  = "auto_reset_credit_5h_disabled"
	PikewayCodexReset7dDisabledKey  = "auto_reset_credit_7d_disabled"
	PikewayCodexResetStateKey       = "codex_auto_reset_credit_state"
	// PikewayCodexResetExpiryKey is ours, not Sub2API's: also use a credit that is about to expire.
	PikewayCodexResetExpiryKey = "pikeway_auto_reset_credit_before_expiry"
)

type pikewayTargetedReset struct {
	OpenAIQuotaOperations
	reset func(context.Context, int64) (*wire.OpenAIQuotaResetResult, error)
}

// ResetCreditTargeted uses exactly this credit. Repeating both IDs repeats the
// same request upstream, so a retry cannot use a second credit.
func (s *OpenAIQuotaService) ResetCreditTargeted(ctx context.Context, providerID int64, creditID, requestID string) (*wire.OpenAIQuotaResetResult, error) {
	ctx, done, err := s.activity.begin(ctx, ErrOpenAIQuotaStopped)
	if err != nil {
		return nil, err
	}
	defer done()
	if creditID == "" || requestID == "" {
		return nil, apperror.BadRequest("OPENAI_QUOTA_TARGETED_RESET_INVALID", "credit and request IDs are required")
	}
	prepared, err := s.PrepareProvider(ctx, providerID)
	if err != nil {
		return nil, err
	}
	// Preparing may take a while; an administrator may have switched it off meanwhile.
	record, err := s.LoadProvider(ctx, providerID)
	if err != nil {
		return nil, err
	}
	if enabled, _ := record.Extra[PikewayCodexResetEnabledKey].(bool); !enabled || !record.Schedulable || record.Status != StatusActive {
		return nil, apperror.Conflict("OPENAI_AUTO_RESET_CREDIT_DISABLED", "automatic resets were switched off")
	}
	raw, err := prepared.Client.PostJSON(ctx, chatGPTRateLimitResetPath, map[string]any{"redeem_request_id": requestID, "credit_id": creditID})
	if err != nil {
		return nil, err
	}
	var result wire.OpenAIQuotaResetResult
	if err := remarshalOpenAIQuotaPayload(raw, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (t pikewayTargetedReset) ResetCredit(ctx context.Context, id int64) (*wire.OpenAIQuotaResetResult, error) {
	return t.reset(ctx, id)
}

// ResetTargeted is Reset for one chosen credit: afterwards the provider's
// cooldown is lifted and its usage read again.
func (s *OpenAIQuotaActions) ResetTargeted(ctx context.Context, providerID int64, reset func(context.Context, int64) (*wire.OpenAIQuotaResetResult, error)) (*OpenAIQuotaResetOutcome, error) {
	return NewOpenAIQuotaActions(pikewayTargetedReset{s.Quota, reset}, s.Recovery, s.Providers, s.Warn).Reset(ctx, providerID)
}
