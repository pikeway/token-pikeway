package antigravity

import (
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_cloak_oauth_scope_test.go verifies exact Unified OAuth refresh scope
// strings, metadata conditions selecting consumer versus business sets, legacy
// omission, and RFC 6749 section 5.1 omitted response scope handling.

func TestAntigravityUnifiedRefreshScopesExactSets(t *testing.T) {
	const (
		consumerWant = "https://www.googleapis.com/auth/cloud-platform " +
			"https://www.googleapis.com/auth/userinfo.email " +
			"https://www.googleapis.com/auth/userinfo.profile " +
			"https://www.googleapis.com/auth/aicode " +
			"https://www.googleapis.com/auth/cclog " +
			"https://www.googleapis.com/auth/experimentsandconfigs"
		businessWant = "https://www.googleapis.com/auth/cloud-platform " +
			"https://www.googleapis.com/auth/userinfo.email " +
			"https://www.googleapis.com/auth/userinfo.profile " +
			"https://www.googleapis.com/auth/cclog " +
			"https://www.googleapis.com/auth/experimentsandconfigs"
	)
	require.Equal(t, consumerWant, strings.Join(UnifiedConsumerScopes, " "))
	require.Equal(t, businessWant, strings.Join(UnifiedBusinessScopes, " "))
	require.NotContains(t, businessWant, "/auth/aicode")

	for _, tc := range []struct {
		name     string
		metadata map[string]any
		want     string
	}{
		{"legacy nil", nil, ""},
		{"legacy oauth_client consumer", map[string]any{"oauth_client": "consumer", "refresh_token": "rt-old"}, ""},
		{"unified default", map[string]any{"oauth_client": "unified", "refresh_token": "rt-uni"}, consumerWant},
		{"unified bool", map[string]any{"unified": true}, consumerWant},
		{"enterprise keyword", map[string]any{"oauth_client": "enterprise"}, consumerWant},
		{"aicode_scope_granted false", map[string]any{"oauth_client": "unified", "aicode_scope_granted": false}, businessWant},
		{"aicode_scope_granted true", map[string]any{"oauth_client": "unified", "aicode_scope_granted": true}, consumerWant},
		{"aicode_scope_granted non-bool string", map[string]any{"oauth_client": "unified", "aicode_scope_granted": "false"}, consumerWant},
		{"account_track business", map[string]any{"oauth_client": "unified", "account_track": " Business "}, businessWant},
		{"account_track consumer", map[string]any{"oauth_client": "unified", "account_track": "consumer"}, consumerWant},
		{"business track takes precedence with granted scope", map[string]any{"oauth_client": "unified", "account_track": "business", "aicode_scope_granted": true}, businessWant},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, AntigravityUnifiedRefreshScopes(tc.metadata))
		})
	}
}

func TestApplyAntigravityRefreshScopeAndEffectiveScope(t *testing.T) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {"rt-1"},
		"client_id":     {"cid"},
	}
	ApplyAntigravityRefreshScope(form, map[string]any{"oauth_client": "unified"})
	require.Equal(t, strings.Join(UnifiedConsumerScopes, " "), form.Get("scope"))
	require.Equal(t, "rt-1", form.Get("refresh_token"))
	require.Equal(t, "cid", form.Get("client_id"))
	require.Equal(t, "refresh_token", form.Get("grant_type"))

	ApplyAntigravityRefreshScope(form, map[string]any{"oauth_client": "consumer"})
	require.False(t, form.Has("scope"))
	ApplyAntigravityRefreshScope(nil, map[string]any{"oauth_client": "unified"})

	require.Equal(t, "https://example/scope-a https://example/scope-b",
		AntigravityEffectiveRefreshScope("  https://example/scope-a https://example/scope-b  ", "ignored"))
	require.Equal(t, strings.Join(UnifiedBusinessScopes, " "),
		AntigravityEffectiveRefreshScope("   ", strings.Join(UnifiedBusinessScopes, " ")))
	require.Equal(t, "", AntigravityEffectiveRefreshScope("", "  "))
}
