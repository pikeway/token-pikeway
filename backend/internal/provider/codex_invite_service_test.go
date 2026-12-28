package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/server/httpx"
)

// TestNormalizeCodexInviteResetGrantType combines reward presence with
// recognized, absent, and future actions. It checks explicit no-reward
// precedence, two known administrator values, and unknown results for the
// configured unresolved cases.
func TestNormalizeCodexInviteResetGrantType(t *testing.T) {
	hasRewards := true
	hasNoRewards := false
	require.Equal(t, "none", normalizeCodexInviteResetGrantType(&hasNoRewards, "workspace_credits"))
	require.Equal(t, "rate_limit_reset", normalizeCodexInviteResetGrantType(&hasRewards, "rate_limit_reset_credit"))
	require.Equal(t, "workspace_credits", normalizeCodexInviteResetGrantType(&hasRewards, "workspace_credits"))
	require.Equal(t, "unknown", normalizeCodexInviteResetGrantType(&hasRewards, "future_reward"))
	require.Equal(t, "unknown", normalizeCodexInviteResetGrantType(nil, ""))
}

// TestNormalizeCodexInviteEmailsRejectsInvalidAndTooMany supplies malformed
// text and six unique addresses in one input. It checks bad-request
// classification and the configured five-address-limit reason for these
// rejected invitation lists.
func TestNormalizeCodexInviteEmailsRejectsInvalidAndTooMany(t *testing.T) {
	_, err := normalizeCodexInviteEmails([]string{"bad-email"})
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, httpx.ErrorCode(err))

	_, err = normalizeCodexInviteEmails([]string{"a@x.com,b@x.com,c@x.com,d@x.com,e@x.com,f@x.com"})
	require.Error(t, err)
	require.Equal(t, "CODEX_INVITE_RESET_EMAIL_LIMIT", apperror.Reason(err))
}

// codexResetCreditClient serves one credit list and records the consumption.
type codexResetCreditClient struct {
	details map[string]any // credit list; nil fails the request
	payload map[string]any // submitted consumption
}

// GetJSON returns the configured credit list.
func (c *codexResetCreditClient) GetJSON(context.Context, string, map[string]string) (map[string]any, error) {
	if c.details == nil {
		return nil, errors.New("unavailable")
	}
	return c.details, nil
}

// PostJSON records the submitted payload.
func (c *codexResetCreditClient) PostJSON(_ context.Context, _ string, payload map[string]any) (map[string]any, error) {
	c.payload = payload
	return map[string]any{"code": "ok"}, nil
}

// TestConsumeSpendsEarliestExpiringCredit targets the available credit that
// expires first and leaves the choice to upstream when that is uncertain.
func TestConsumeSpendsEarliestExpiringCredit(t *testing.T) {
	const late = `{"id":"late","expires_at":"2026-12-26T00:00:00Z"}`
	for name, test := range map[string]struct{ details, chosen, want string }{
		"earliest": {`{"available_count":2,"credits":[` + late + `,{"id":"spent","status":"used","expires_at":"2026-12-01T00:00:00Z"},{"id":"early","status":"available","expires_at":"2026-12-03T00:00:00Z"}]}`, "", "early"},
		"chosen":   {`{"credits":[` + late + `,{"id":"early","expires_at":"2026-12-03T00:00:00Z"}]}`, "late", "late"},
		"failed":   {`null`, "", ""},
		"no id":    {`{"credits":[` + late + `,{"expires_at":"2026-12-03T00:00:00Z"}]}`, "", ""},
		"expiry":   {`{"credits":[` + late + `,{"id":"odd","expires_at":"soon"}]}`, "", ""},
		"unlisted": {`{"available_count":2,"credits":[` + late + `]}`, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			client := &codexResetCreditClient{}
			require.NoError(t, json.Unmarshal([]byte(test.details), &client.details))
			service := &CodexInviteResetService{Options: CodexInviteResetOptions{
				Read: func(context.Context, int64) (*Record, error) {
					return &Record{ID: 1, Platform: "openai", Type: "oauth"}, nil
				},
				Client: func(context.Context, *Record) (CodexInviteClient, error) { return client, nil },
				NewID:  func() string { return "request" },
			}}
			result, err := service.Consume(t.Context(), 1, test.chosen)
			require.NoError(t, err)
			require.Equal(t, test.want, result.CreditID)
			got, _ := client.payload["credit_id"].(string)
			require.Equal(t, test.want, got)
		})
	}
}
