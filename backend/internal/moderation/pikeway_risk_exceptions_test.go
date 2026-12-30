package moderation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/settings"
)

// pikeway_risk_exceptions_test.go covers local decisions, deferred evidence,
// partial settings validation and Cyber policy without replaying upstream input.

type pikewayCyberEvidenceRepo struct {
	contentModerationTestRepo
	policy ContentModerationCyberWarningPolicy
}

func (r *pikewayCyberEvidenceRepo) CreateCyberWarningAndApplyUserBan(_ context.Context, warning *ContentModerationCyberWarning, policy ContentModerationCyberWarningPolicy) (bool, error) {
	r.policy = policy
	r.cyberWarnings = append(r.cyberWarnings, *warning)
	return false, nil
}

func TestPikewayRiskConfigPartialAndInvalid(t *testing.T) {
	store := &contentModerationTestSettingRepo{values: map[string]string{}}
	svc := newTestModeration(store, nil, nil, nil, nil, nil, nil)
	value := "17, 18"
	view, err := svc.UpdateConfig(t.Context(), UpdateContentModerationConfigInput{PikewayRiskExceptionInput: PikewayRiskExceptionInput{CyberPolicyUserAllowlist: &value}})
	require.NoError(t, err)
	require.Equal(t, value, view.CyberPolicyUserAllowlist)
	view, err = svc.UpdateConfig(t.Context(), UpdateContentModerationConfigInput{})
	require.NoError(t, err)
	require.Equal(t, value, view.CyberPolicyUserAllowlist)
	before := store.values[SettingKeyContentModerationConfig]
	invalid := "17, -2"
	_, err = svc.UpdateConfig(t.Context(), UpdateContentModerationConfigInput{PikewayRiskExceptionInput: PikewayRiskExceptionInput{CyberPolicyUserAllowlist: &invalid}})
	require.Error(t, err)
	require.Equal(t, before, store.values[SettingKeyContentModerationConfig])
	value = ""
	view, err = svc.UpdateConfig(t.Context(), UpdateContentModerationConfigInput{PikewayRiskExceptionInput: PikewayRiskExceptionInput{CyberPolicyUserAllowlist: &value}})
	require.NoError(t, err)
	require.Empty(t, view.CyberPolicyUserAllowlist)
}

func TestPikewayRiskLocalDecisionsAndDeferredRemoval(t *testing.T) {
	for _, kind := range []string{"keyword", "hash", "api", "observe"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++
				_, _ = w.Write([]byte(`{"results":[{"category_scores":{"sexual":0.99}}]}`))
			}))
			defer server.Close()
			cfg := defaultContentModerationConfig()
			cfg.Enabled, cfg.BaseURL, cfg.APIKeys, cfg.RetryCount = true, server.URL, []string{"test-key"}, 0
			cfg.CyberPolicyUserAllowlist = "17"
			if kind == "keyword" {
				cfg.BlockedKeywords = []string{"fixture"}
			}
			if kind == "hash" {
				cfg.PreHashCheckEnabled = true
			}
			if kind == "observe" {
				cfg.Mode = ContentModerationModeObserve
			}
			raw, err := json.Marshal(cfg)
			require.NoError(t, err)
			store := &contentModerationTestSettingRepo{values: map[string]string{settings.SettingKeyRiskControlEnabled: "true", SettingKeyContentModerationConfig: string(raw)}}
			repo := &contentModerationTestRepo{}
			hash := &contentModerationTestHashCache{hasResultUsed: true, hasResult: kind == "hash"}
			users := &contentModerationTestUserRepo{user: &User{ID: 17, Status: StatusActive}}
			svc := newTestModeration(store, repo, hash, nil, users, nil, nil)
			input := ContentModerationCheckInput{UserID: 17, BillingUserID: 99, Protocol: ContentModerationProtocolOpenAIResponses, Body: []byte(`{"input":"fixture"}`), NoMediaRetention: true}
			decision, err := svc.Check(t.Context(), input)
			require.NoError(t, err)
			require.True(t, decision.Allowed)
			require.False(t, decision.Blocked)
			// No workers run: remove policy before manually executing the admitted task.
			task := <-svc.asyncQueue
			cfg.CyberPolicyUserAllowlist = ""
			cfg.normalize()
			if task.log == nil {
				delay := 1
				svc.checkSync(t.Context(), task.input, cfg, task.content, task.inputHash, &delay, false)
			} else {
				svc.persistContentModerationLog(t.Context(), task.config, task.log, task.inputHash, task.recordHash, task.applySideEffects)
			}
			logs := repo.snapshotLogs()
			require.Len(t, logs, 1)
			require.Equal(t, PikewayRiskLogOnly, logs[0].Mode)
			require.True(t, logs[0].Flagged)
			if kind == "api" {
				require.Equal(t, ContentModerationActionBlock, logs[0].Action)
			}
			require.Zero(t, logs[0].ViolationCount)
			require.False(t, logs[0].AutoBanned)
			require.Empty(t, logs[0].InputItems)
			require.Empty(t, hash.recorded)
			require.Empty(t, users.updated)
			if kind == "api" || kind == "observe" {
				require.Equal(t, 1, calls)
			} else {
				require.Zero(t, calls)
			}
			if kind != "observe" {
				// A different actor does not inherit the payer's exception.
				input.UserID, input.BillingUserID = 18, 17
				decision, err = svc.Check(t.Context(), input)
				require.NoError(t, err)
				require.True(t, decision.Blocked)
			}
		})
	}
}

func TestPikewayRiskCyberRetainsRefusalEvidence(t *testing.T) {
	cfg := defaultContentModerationConfig()
	cfg.CyberPolicyUserAllowlist, cfg.CyberAutoBanEnabled, cfg.CyberBanThreshold = "17", true, 1
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	repo := &pikewayCyberEvidenceRepo{}
	svc := newTestModeration(&contentModerationTestSettingRepo{values: map[string]string{settings.SettingKeyRiskControlEnabled: "true", SettingKeyContentModerationConfig: string(raw)}}, repo, nil, nil, nil, nil, nil)
	warning, err := svc.RecordCyberWarning(t.Context(), ContentModerationCyberWarningInput{UserID: 17, BillingUserID: 99, UpstreamStatus: 403, ResponseBody: []byte(`{"error":{"code":"cyber_policy","message":"upstream refusal"}}`)})
	require.NoError(t, err)
	require.NotNil(t, warning)
	require.True(t, warning.RiskLogOnly)
	require.False(t, repo.policy.AutoBanEnabled)
	require.Equal(t, 403, warning.UpstreamStatus)
	require.Equal(t, "upstream refusal", warning.WarningText)
	require.False(t, warning.AutoBanned)
	require.Len(t, repo.cyberWarnings, 1)
}
