package antigravity

import (
	"net/url"
	"strings"
)

var (
	// pikeway_cloak_oauth_scope.go implements Unified OAuth refresh scope rules and
	// runtime-configured client credentials without embedded secrets.
	// UnifiedClientID optionally holds the configured fallback Unified OAuth client ID.
	UnifiedClientID string
	// UnifiedClientSecret optionally holds the configured fallback Unified OAuth client secret.
	UnifiedClientSecret string

	// Unified OAuth scope sets requested on Unified OAuth token exchanges and
	// refreshes, in upstream Antigravity CLI order. Treat as read-only.
	// UnifiedConsumerScopes lists the six consumer scopes including auth/aicode.
	UnifiedConsumerScopes = []string{
		"https://www.googleapis.com/auth/cloud-platform",
		"https://www.googleapis.com/auth/userinfo.email",
		"https://www.googleapis.com/auth/userinfo.profile",
		"https://www.googleapis.com/auth/aicode",
		"https://www.googleapis.com/auth/cclog",
		"https://www.googleapis.com/auth/experimentsandconfigs",
	}
	// UnifiedBusinessScopes lists the five core business scopes without auth/aicode.
	UnifiedBusinessScopes = []string{
		"https://www.googleapis.com/auth/cloud-platform",
		"https://www.googleapis.com/auth/userinfo.email",
		"https://www.googleapis.com/auth/userinfo.profile",
		"https://www.googleapis.com/auth/cclog",
		"https://www.googleapis.com/auth/experimentsandconfigs",
	}
)

// ConfigureUnifiedOAuthClient sets the process-wide fallback Unified OAuth client
// credentials used when provider credential metadata does not supply its own.
func ConfigureUnifiedOAuthClient(clientID, clientSecret string) {
	UnifiedClientID = strings.TrimSpace(clientID)
	UnifiedClientSecret = strings.TrimSpace(clientSecret)
}

// UnifiedOAuthClientCredentials returns explicit per-credential client_id and
// client_secret values from metadata when present, otherwise the configured
// package-level fallback values. Both default to empty when unconfigured.
func UnifiedOAuthClientCredentials(metadata map[string]any) (string, string) {
	clientID, clientSecret := UnifiedClientID, UnifiedClientSecret
	if metadata != nil {
		if v, ok := metadata["client_id"].(string); ok && strings.TrimSpace(v) != "" {
			clientID = strings.TrimSpace(v)
		}
		if v, ok := metadata["client_secret"].(string); ok && strings.TrimSpace(v) != "" {
			clientSecret = strings.TrimSpace(v)
		}
	}
	return clientID, clientSecret
}

// AntigravityUnifiedRefreshScopes returns the explicit space-delimited scope
// parameter for a Unified OAuth refresh_token grant: UnifiedBusinessScopes when
// aicode_scope_granted is boolean false or the account track is business, and
// UnifiedConsumerScopes otherwise. Non-Unified credentials return "" so legacy
// refresh forms do not carry a scope parameter.
func AntigravityUnifiedRefreshScopes(metadata map[string]any) string {
	if !IsUnifiedOAuthMetadata(metadata) {
		return ""
	}
	if granted, explicit := metadata["aicode_scope_granted"].(bool); explicit && !granted {
		return strings.Join(UnifiedBusinessScopes, " ")
	}
	if AccountTrackForMetadata(metadata) == AccountTrackBusiness {
		return strings.Join(UnifiedBusinessScopes, " ")
	}
	return strings.Join(UnifiedConsumerScopes, " ")
}

// ApplyAntigravityRefreshScope sets the explicit Unified scope parameter on form
// from credential metadata, or removes any existing scope key for legacy
// credentials. Non-scope form fields and a nil form are left untouched.
func ApplyAntigravityRefreshScope(form url.Values, metadata map[string]any) {
	if form == nil {
		return
	}
	if scope := AntigravityUnifiedRefreshScopes(metadata); scope != "" {
		form.Set("scope", scope)
		return
	}
	form.Del("scope")
}

// AntigravityEffectiveRefreshScope resolves the scope to store on a token after a
// refresh following RFC 6749 section 5.1: a non-blank trimmed response scope wins,
// and when the token response omits scope on a scoped request the accepted
// requested scope is recorded. An explicit blank request only applies when the
// response also omits scope.
func AntigravityEffectiveRefreshScope(responseScope, requestedScope string) string {
	if granted := strings.TrimSpace(responseScope); granted != "" {
		return granted
	}
	return strings.TrimSpace(requestedScope)
}
