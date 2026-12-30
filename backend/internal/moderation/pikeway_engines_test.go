package moderation

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_engines_test.go checks persisted profile switching and isolated
// credentials, thresholds, health and draft test configuration.
func TestPikewayEngineProfilesRoundTrip(t *testing.T) {
	service := newTestModeration(&contentModerationTestSettingRepo{values: map[string]string{}}, nil, nil, nil, nil, nil, nil)
	openaiKey, typeSafeKey := []string{"same-secret"}, []string{"same-secret"}
	openai, typesafe := PikewayModerationOpenAI, PikewayModerationTypeSafe
	openaiThresholds, typesafeThresholds := map[string]float64{"sexual": 0.7}, map[string]float64{"sexual": 0.9}
	_, err := service.UpdateConfig(t.Context(), UpdateContentModerationConfigInput{APIKeys: &openaiKey, Thresholds: &openaiThresholds})
	require.NoError(t, err)
	view, err := service.UpdateConfig(t.Context(), UpdateContentModerationConfigInput{PikewayEngineInput: PikewayEngineInput{Engine: &typesafe}, APIKeys: &typeSafeKey, Thresholds: &typesafeThresholds})
	require.NoError(t, err)
	require.Equal(t, typesafe, view.Engine)
	require.Equal(t, "https://api.typesafe.ai", view.BaseURL)
	require.Equal(t, 0.9, view.Thresholds["sexual"])
	require.Equal(t, 0.7, view.EngineConfigs[openai].Thresholds["sexual"])
	require.NotEqual(t, view.APIKeyStatuses[0].KeyHash, view.EngineConfigs[openai].APIKeyStatuses[0].KeyHash)
	service.markAPIKeyError("same-secret", "typesafe request rejected", 1, 401, typesafe)
	cfg, err := service.loadConfig(t.Context())
	require.NoError(t, err)
	require.Equal(t, "frozen", service.apiKeyStatuses(cfg.pikewayEffectiveConfig(typesafe))[0].Status)
	require.Equal(t, "unknown", service.apiKeyStatuses(cfg.pikewayEffectiveConfig(openai))[0].Status)
	view, err = service.UpdateConfig(t.Context(), UpdateContentModerationConfigInput{PikewayEngineInput: PikewayEngineInput{Engine: &openai}})
	require.NoError(t, err)
	require.Equal(t, "https://api.openai.com", view.BaseURL)
	require.Equal(t, 0.7, view.Thresholds["sexual"])
	encoded, err := json.Marshal(view)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "same-secret")
	// Scoped hash deletion targets only the requested engine.
	hashes := []string{view.EngineConfigs[typesafe].APIKeyStatuses[0].KeyHash}
	view, err = service.UpdateConfig(t.Context(), UpdateContentModerationConfigInput{PikewayEngineInput: PikewayEngineInput{Engine: &typesafe}, DeleteAPIKeyHashes: &hashes})
	require.NoError(t, err)
	require.Zero(t, view.APIKeyCount)
	require.Equal(t, 1, view.EngineConfigs[openai].APIKeyCount)
}

func TestPikewayEngineDefaultsAndDraftSelection(t *testing.T) {
	cfg, err := parseContentModerationConfig(`{"api_key":"legacy"}`)
	require.NoError(t, err)
	require.Equal(t, PikewayModerationOpenAI, cfg.Engine)
	require.Equal(t, ContentModerationDefaultThresholds(), cfg.TypeSafe.Thresholds)
	selected, err := pikewayTestEngine(cfg, PikewayModerationTypeSafe)
	require.NoError(t, err)
	require.Empty(t, selected.APIKeys)
	require.Equal(t, "jev-latest", selected.Model)
	require.Equal(t, []string{"legacy"}, cfg.APIKeys)
	_, err = pikewayTestEngine(cfg, "unknown")
	require.Error(t, err)
	cloned := cloneContentModerationConfig(cfg)
	cloned.TypeSafe.Thresholds["sexual"] = 0
	require.NotZero(t, cfg.TypeSafe.Thresholds["sexual"])
}
