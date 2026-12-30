package site

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/settings"
)

// pikeway_frontend_urls_test.go covers exact Origin selection and hostile input fallback.
func TestPikewayPasswordResetFrontendURL(t *testing.T) {
	values := []string{"https://panel.example/portal/", "https://second.example:8443/app"}
	raw, err := json.Marshal(values)
	require.NoError(t, err)
	repo := &displayValues{values: map[string]string{settings.SettingKeyFrontendURL: "https://default.example/base", PikewayFrontendURLAllowlistKey: string(raw)}}
	reader := NewDisplaySettings(repo, func() string { return "https://deployment.example" })
	for _, origin := range []string{"", "null", "https://evil.example", "https://panel.example.evil", "https://panel.example/", "https://panel.example/path", "https://panel.example?", "https://user@panel.example", "https://panel.example\n", "https://panel.example https://evil.example"} {
		require.Equal(t, "https://default.example/base", reader.PikewayPasswordResetFrontendURL(t.Context(), origin), origin)
	}
	require.Equal(t, values[0], reader.PikewayPasswordResetFrontendURL(t.Context(), "https://panel.example"))
	require.Equal(t, values[1], reader.PikewayPasswordResetFrontendURL(t.Context(), "https://second.example:8443"))
	repo.values[PikewayFrontendURLAllowlistKey] = `["https://panel.example/one","https://panel.example/two"]`
	require.Equal(t, "https://default.example/base", reader.PikewayPasswordResetFrontendURL(t.Context(), "https://panel.example"))
}

func TestPikewayFrontendURLParticipant(t *testing.T) {
	registry, err := settings.NewRegistry(SettingsParticipant())
	require.NoError(t, err)
	changes, err := registry.Prepare(t.Context(), settings.Fields{PikewayFrontendURLAllowlistKey: json.RawMessage(`["https://panel.example/base/"]`)}, nil)
	require.NoError(t, err)
	require.Len(t, changes, 1)
	require.Equal(t, `["https://panel.example/base/"]`, changes[0].Values[PikewayFrontendURLAllowlistKey])
	parsed := ReadAdminSettings(changes[0].Values)
	require.Equal(t, []string{"https://panel.example/base/"}, parsed.FrontendURLAllowlist)
	changes, err = registry.Prepare(t.Context(), settings.Fields{SettingKeyDocURL: json.RawMessage(`"https://docs.example"`)}, changes[0].Values)
	require.NoError(t, err)
	require.NotContains(t, changes[0].Values, PikewayFrontendURLAllowlistKey)
	_, err = registry.Prepare(t.Context(), settings.Fields{PikewayFrontendURLAllowlistKey: json.RawMessage(`["https://user@panel.example"]`)}, nil)
	require.Error(t, err)
}

func TestPikewayValidateFrontendURLs(t *testing.T) {
	for _, base := range []string{"/relative", "//host", "https://user:pass@host", "https://host?", "https://host#", "javascript:alert(1)", "https://host\\evil", "https://host/path\nmore", "https://:443"} {
		_, err := PikewayValidateFrontendURLs([]string{base})
		require.Error(t, err, base)
	}
	got, err := PikewayValidateFrontendURLs([]string{" https://host/base/ ", "https://host/base/"})
	require.NoError(t, err)
	require.Equal(t, []string{"https://host/base/"}, got)
}
