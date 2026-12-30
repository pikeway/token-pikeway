package harness_regression

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/egress"
)

// harness_header_mapping_scenario_test.go covers egress/header_overrides.go and
// egress/header_templates.go (capability 9). The gateway already had managed
// header overrides with {{user.id}} placeholders, so these tests use that syntax
// in place of the ${user_id} form of the compatibility inventory.

var headerVars = egress.HeaderTemplateVars{
	egress.HeaderVarUserID:       "1007",
	egress.HeaderVarAPIKeyID:     "7",
	egress.HeaderVarGroupID:      "9",
	egress.HeaderVarRequestID:    "req_1",
	egress.HeaderVarUserUsername: "{{user.id}}",
}

// TestHeaderMapping_AdminConfigured normalizes a provider's header table when it
// is saved and applies exactly that table to requests.
func TestHeaderMapping_AdminConfigured(t *testing.T) {
	credentials := map[string]any{
		egress.CredKeyHeaderOverrideEnabled: true,
		egress.CredKeyHeaderOverrides:       map[string]any{" X-Tenant ": "tenant-{{ user.id }}", "OpenAI-Beta": "responses=v1", "X-Empty": ""},
	}
	require.NoError(t, egress.NormalizeHeaderOverrideCredentials(credentials))
	require.Equal(t, map[string]any{"x-tenant": "tenant-{{user.id}}", "openai-beta": "responses=v1", "x-empty": ""}, credentials[egress.CredKeyHeaderOverrides])
	require.Equal(t, map[string]string{"x-tenant": "tenant-1007", "openai-beta": "responses=v1"},
		egress.ResolveHeaderOverridesWithVars(map[string]string{"X-Tenant": "tenant-{{user.id}}", "OpenAI-Beta": "responses=v1", "X-Empty": ""}, headerVars))
	require.Nil(t, egress.ResolveHeaderOverridesWithVars(nil, headerVars), "nothing is added unless an administrator configured it")

	for name, table := range map[string]any{
		"not an object":      "X-Tenant: a",
		"value not a string": map[string]any{"X-Tenant": 7},
		"duplicate name":     map[string]any{"X-Tenant": "a", "x-tenant": "b"},
		"invalid name":       map[string]any{"X Tenant": "a"},
		"line break":         map[string]any{"X-Tenant": "a\r\nX-Admin: 1"},
	} {
		t.Run(name, func(t *testing.T) {
			credentials := map[string]any{egress.CredKeyHeaderOverrides: table}
			require.Error(t, egress.NormalizeHeaderOverrideCredentials(credentials))
			require.Equal(t, table, credentials[egress.CredKeyHeaderOverrides], "a rejected table is not half saved")
		})
	}
}

// TestHeaderMapping_VariableSubstitution renders request identity into headers
// and never lets a value expand a second time.
func TestHeaderMapping_VariableSubstitution(t *testing.T) {
	for template, want := range map[string]string{
		"{{user.id}}":                        "1007",
		"{{api_key.id}}":                     "7",
		"{{group.id}}":                       "9",
		"{{request.id}}":                     "req_1",
		"u{{user.id}}/k{{api_key.id}}":       "u1007/k7",
		`{"user":"{{user.id}}","nested":{}}`: `{"user":"1007","nested":{}}`,
		"{{user.username}}":                  "{{user.id}}",
		"static":                             "static",
		"{{team.id}}":                        "", // a personal key has no team
		"team_{{team.id}}":                   "", // no header rather than half a value
		"{{unknown}}":                        "",
		"{{user.id":                          "",
	} {
		t.Run(template, func(t *testing.T) {
			resolved := egress.ResolveHeaderOverridesWithVars(map[string]string{"X-Value": template}, headerVars)
			require.Equal(t, want, resolved["x-value"])
			_, present := resolved["x-value"]
			require.Equal(t, want != "", present)
		})
	}
	t.Run("a value cannot add a header", func(t *testing.T) {
		vars := egress.HeaderTemplateVars{egress.HeaderVarUserUsername: "eve\r\nAuthorization: Bearer x"}
		require.Empty(t, egress.ResolveHeaderOverridesWithVars(map[string]string{"X-User": "{{user.username}}"}, vars))
	})
	t.Run("unknown variables are refused when saved", func(t *testing.T) {
		for _, template := range []string{"{{unknown}}", "{{}}", "{{user.id", "{{user.{{id}}}}"} {
			require.Error(t, egress.NormalizeHeaderOverrideCredentials(map[string]any{egress.CredKeyHeaderOverrides: map[string]any{"X-Value": template}}), template)
		}
	})
}

// TestHeaderMapping_AuthHeaderProtection keeps credentials, transport headers
// and session identity out of reach of the mapping, in both directions.
func TestHeaderMapping_AuthHeaderProtection(t *testing.T) {
	for _, name := range []string{
		"Authorization", "X-Api-Key", "X-Goog-Api-Key", "Proxy-Authorization", "Cookie",
		"Host", "Content-Length", "Content-Type", "Transfer-Encoding", "Connection", "Sec-WebSocket-Key",
		"Session_id", "Conversation_id", "X-Claude-Code-Session-Id", "X-Codex-Turn-State", "ChatGPT-Account-Id",
	} {
		t.Run(name, func(t *testing.T) {
			require.True(t, egress.IsHeaderOverrideBlockedName(strings.ToLower(name)))
			require.Error(t, egress.NormalizeHeaderOverrideCredentials(map[string]any{egress.CredKeyHeaderOverrides: map[string]any{name: "x"}}), "refused when saved")
			require.Equal(t, map[string]string{"x-ok": "1"},
				egress.ResolveHeaderOverridesWithVars(map[string]string{name: "x", "X-Ok": "1"}, headerVars), "ignored if an old table still holds it")
			require.False(t, egress.IsValidHeaderTemplateVariable(egress.HeaderVarClientHeaderPrefix+strings.ToLower(name)), "its client value cannot be copied elsewhere")
		})
	}
}
