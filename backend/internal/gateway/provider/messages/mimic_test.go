package messages

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/gateway"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	claude "github.com/TokenFlux/TokenRouter/internal/upstream/anthropic"
)

// TestApplyClaudeCodeOAuthMimicryToBody_HaikuRewritesSystem converts a Haiku
// OAuth request carrying a client system string. The billing and Claude Code
// system blocks appear, and the client instructions move into messages.
func TestApplyClaudeCodeOAuthMimicryToBody_HaikuRewritesSystem(t *testing.T) {
	provider := &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, ID: 405, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth}}
	body := []byte(`{"model":"claude-haiku-4-5","system":"Pi project instructions","messages":[{"role":"user","content":"hello"}]}`)
	svc := NewRuntime(Dependencies{}, Options{Configured: true})

	out := svc.mimic(
		context.Background(), (*requestBoundaryFixture)(nil), &AttemptState{},

		provider, body, "Pi project instructions", "claude-haiku-4-5",
	)

	system := gjson.GetBytes(out, "system").Array()
	require.Len(t, system, 3)
	require.Contains(t, system[0].Get("text").String(), "x-anthropic-billing-header:")
	require.Equal(t, claude.ClaudeCodeSystemPrompt, system[1].Get("text").String())
	require.Contains(t, gjson.GetBytes(out, "messages.0.content.0.text").String(), "Pi project instructions")
	require.Equal(t, "claude-haiku-4-5", gjson.GetBytes(out, "model").String())
}

// TestApplyClaudeCodeOAuthMimicryToBody_FableOmitsRefusedExpansion converts a
// Fable OAuth request carrying a client system string. Two identity blocks
// remain, the expansion is absent, and the caller system moves into a role:system
// message immediately after the first user message run.
func TestApplyClaudeCodeOAuthMimicryToBody_FableOmitsRefusedExpansion(t *testing.T) {
	provider := &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, ID: 406, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth}}
	body := []byte(`{"model":"claude-fable-5","system":"Project instructions","messages":[{"role":"user","content":"hello"}]}`)
	svc := NewRuntime(Dependencies{}, Options{Configured: true})

	out := svc.mimic(
		context.Background(), (*requestBoundaryFixture)(nil), &AttemptState{},

		provider, body, "Project instructions", "claude-fable-5",
	)

	system := gjson.GetBytes(out, "system").Array()
	require.Len(t, system, 2)
	require.Contains(t, system[0].Get("text").String(), "x-anthropic-billing-header:")
	require.Equal(t, claude.ClaudeCodeSystemPrompt, system[1].Get("text").String())
	require.NotContains(t, string(out), claude.ClaudeCodeSystemPromptExpansion)
	require.Equal(t, "hello", gjson.GetBytes(out, "messages.0.content").String())
	require.Equal(t, "system", gjson.GetBytes(out, "messages.1.role").String())
	require.Contains(t, gjson.GetBytes(out, "messages.1.content.0.text").String(), "Project instructions")
}

// TestGatewayClientDatelineNormalization_Scope compares provider eligibility
// with absent, disabled, and reenabled settings. OAuth and Setup Token
// normalize only while the setting allows the eligible Anthropic path.
func TestGatewayClientDatelineNormalization_Scope(t *testing.T) {
	repo := &betaSettingsFixture{values: map[string]string{}}
	svc := NewRuntime(Dependencies{Settings: newBetaRuntime(repo.values)}, Options{})
	ctx := context.Background()

	// An absent setting enables normalization by default.
	require.True(t, svc.shouldNormalizeDateline(ctx, &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth}}))
	require.True(t, svc.shouldNormalizeDateline(ctx, &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeSetupToken}}))
	require.False(t, svc.shouldNormalizeDateline(ctx, &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeAPIKey}}))
	require.False(t, svc.shouldNormalizeDateline(ctx, &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth}}))

	// Disabling the setting excludes both eligible credential types.
	repo.values[gateway.SettingKeyEnableClientDatelineNormalization] = "false"
	// Invalidate the settings snapshot after changing the fixture value so
	// the next eligibility check reads the updated flag during the same
	// test.
	svc.dependencies.Settings = newBetaRuntime(repo.values)
	require.False(t, svc.shouldNormalizeDateline(ctx, &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth}}))
	require.False(t, svc.shouldNormalizeDateline(ctx, &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeSetupToken}}))

	// Re-enabling the setting takes effect after invalidation.
	repo.values[gateway.SettingKeyEnableClientDatelineNormalization] = "true"
	// Invalidate the settings snapshot after changing the fixture value so
	// the next eligibility check reads the updated flag during the same
	// test.
	svc.dependencies.Settings = newBetaRuntime(repo.values)
	require.True(t, svc.shouldNormalizeDateline(ctx, &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth}}))
}

// TestGatewayClientDatelineNormalization_HelperNoRewrite combines disabled and
// ineligible paths with recognized and ordinary user text. The helper reports
// nil and false for unchanged bodies, and returns normalized dates for eligible
// requests.
func TestGatewayClientDatelineNormalization_HelperNoRewrite(t *testing.T) {
	repo := &betaSettingsFixture{values: map[string]string{
		gateway.SettingKeyEnableClientDatelineNormalization: "true",
	}}
	svc := NewRuntime(Dependencies{Settings: newBetaRuntime(repo.values)}, Options{})
	ctx := context.Background()

	dirty := []byte(`{"messages":[{"role":"user","content":"<system-reminder>\nToday’s date is 2026/07/01.\n</system-reminder>"}]}`)
	clean := []byte(`{"messages":[{"role":"user","content":"just hello"}]}`)

	// API key requests keep the fingerprint text unchanged.
	next, ok := svc.normalizeDateline(ctx, &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeAPIKey}}, dirty)
	require.False(t, ok)
	require.Nil(t, next)

	// A missing provider skips normalization.
	next, ok = svc.normalizeDateline(ctx, nil, dirty)
	require.False(t, ok)
	require.Nil(t, next)

	// An eligible provider with no dateline reports no change.
	next, ok = svc.normalizeDateline(ctx, &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth}}, clean)
	require.False(t, ok)
	require.Nil(t, next)

	// OAuth requests normalize the dateline.
	next, ok = svc.normalizeDateline(ctx, &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth}}, dirty)
	require.True(t, ok)
	require.NotNil(t, next)
	require.Contains(t, string(next), "Today's date is 2026-07-01.")
	require.NotContains(t, string(next), "2026/07/01")
	require.NotContains(t, string(next), "Today’s date is")

	// Setup Token requests also normalize the dateline.
	next, ok = svc.normalizeDateline(ctx, &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeSetupToken}}, dirty)
	require.True(t, ok)
	require.Contains(t, string(next), "Today's date is 2026-07-01.")

	// The disabled setting overrides provider eligibility.
	repo.values[gateway.SettingKeyEnableClientDatelineNormalization] = "false"
	// Invalidate the settings snapshot after changing the fixture value so
	// the next eligibility check reads the updated flag during the same
	// test.
	svc.dependencies.Settings = newBetaRuntime(repo.values)
	next, ok = svc.normalizeDateline(ctx, &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth}}, dirty)
	require.False(t, ok)
	require.Nil(t, next)
}

// TestGatewayClientDatelineNormalization_LeavesUserProseUntouched uses
// fingerprint-like date prose outside a system-reminder block on an eligible
// provider. Both runtime and protocol normalizer report unchanged bytes and no
// detected datelines.
func TestGatewayClientDatelineNormalization_LeavesUserProseUntouched(t *testing.T) {
	repo := &betaSettingsFixture{values: map[string]string{
		gateway.SettingKeyEnableClientDatelineNormalization: "true",
	}}
	svc := NewRuntime(Dependencies{Settings: newBetaRuntime(repo.values)}, Options{})
	ctx := context.Background()

	// User prose resembling a fingerprint remains unchanged outside
	// system-reminder blocks.
	body := []byte(`{"messages":[{"role":"user","content":"I wrote: Today’s date is 2026/07/01. What do you think?"}]}`)
	next, ok := svc.normalizeDateline(ctx, &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth}}, body)
	require.False(t, ok, "must not rewrite user prose outside <system-reminder>")
	require.Nil(t, next)

	// The underlying normalizer also limits its scan to system-reminder
	// blocks.
	out, hits, changed := claude.NormalizeDateline(body)
	require.False(t, changed)
	require.Empty(t, hits)
	require.Equal(t, body, out)
}

func TestCloakRuntimeSystemParityAndTitle280HelperRecognition(t *testing.T) {
	provider := &gatewayprovider.ExecutionProvider{Record: providercore.Record{LoadLocation: time.LoadLocation, ID: 951, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth}}
	svc := NewRuntime(Dependencies{}, Options{Configured: true})

	uid := `{"device_id":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","account_uuid":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","session_id":"11111111-2222-4333-8444-555555555555"}`
	titleBody := []byte(`{"model":"claude-haiku-4-5-20251001","max_tokens":80,"messages":[{"role":"user","content":"generate title"}],"metadata":{"user_id":` + strconv.Quote(uid) + `},"output_config":{"format":{"type":"json_schema","schema":{"type":"object"}}}}`)
	titleReq := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	titleHeaders := map[string]string{
		"Accept": "application/json", "Accept-Encoding": "gzip, deflate, br, zstd", "Content-Type": "application/json",
		"User-Agent": "claude-cli/2.1.280 (external, cli)", "X-App": "cli",
		"Anthropic-Beta":    "oauth-2025-04-20,interleaved-thinking-2025-05-14,redact-thinking-2026-02-12,thinking-token-count-2026-05-13,context-management-2025-06-27,prompt-caching-scope-2026-01-05,structured-outputs-2025-12-15,server-side-fallback-2026-06-01,fallback-credit-2026-06-01,cache-diagnosis-2026-04-07",
		"Anthropic-Version": "2023-06-01", "Anthropic-Dangerous-Direct-Browser-Access": "true",
		"X-Claude-Code-Session-Id": "11111111-2222-4333-8444-555555555555", "X-Client-Request-Id": "66666666-7777-4888-8999-aaaaaaaaaaaa",
		"X-Stainless-Lang": "js", "X-Stainless-Runtime": "node", "X-Stainless-Package-Version": "0.112.1", "X-Stainless-Runtime-Version": "v26.3.0",
		"X-Stainless-OS": "MacOS", "X-Stainless-Arch": "arm64", "X-Stainless-Retry-Count": "0", "X-Stainless-Timeout": "600",
	}
	for k, v := range titleHeaders {
		titleReq.Header.Set(k, v)
	}
	titleBoundary := &requestBoundaryFixture{Request: titleReq}
	titleAttempt := newAttempt(svc, titleBoundary, provider)
	require.True(t, titleAttempt.IsClaudeCode(context.Background(), titleBody, uid), "measured 2.1.280 title helper recognized as confirmed native and bypasses cloak")

	// Unconfirmed direct Messages OAuth defaults to cloak via policy helper.
	rawBody := []byte(`{"model":"claude-opus-5-5","system":"Caller project system","metadata":{"user_id":` + strconv.Quote(uid) + `},"messages":[{"role":"user","content":"first question"}]}`)
	shouldCloak := claude.ShouldDefaultOAuthCloak(claude.ClaudeCloakPolicyInput{
		TokenType: "oauth", ConfirmedClaudeCode: false, DirectMessages: true, ProfileClaudeCodeCLI: true,
	})
	require.True(t, shouldCloak)
	require.False(t, claude.ShouldDefaultOAuthCloak(claude.ClaudeCloakPolicyInput{TokenType: "oauth", ConfirmedClaudeCode: true, DirectMessages: true}))

	msgBoundary := &requestBoundaryFixture{Request: httptest.NewRequest(http.MethodPost, "/v1/messages", nil)}
	msgBoundary.Request.Header.Set("User-Agent", "pi/0.51.0")
	msgState := &AttemptState{}
	mBody := svc.mimic(context.Background(), msgBoundary, msgState, provider, rawBody, "Caller project system", "claude-opus-5-5")
	require.True(t, msgState.CloakSystemPrepared)

	mReq, mWire, err := svc.buildRequest(context.Background(), msgBoundary, msgState, provider, mBody, "tok", "oauth", "claude-opus-5-5", true, true)
	require.NoError(t, err)

	ctState := &AttemptState{}
	ctAttempt := newAttempt(svc, msgBoundary, provider)
	ctAttempt.state = ctState
	cPrepared := ctAttempt.PrepareCloakSystem(context.Background(), rawBody, "claude-opus-5-5")
	cPrepared = ctAttempt.NormalizeOAuth(cPrepared, claude.ClaudeOAuthNormalizeOptions{Entrypoint: "cli"})
	ctReq, cWire, err := svc.buildCountRequest(context.Background(), msgBoundary, ctState, provider, cPrepared, "tok", "oauth", "claude-opus-5-5", true, false)
	require.NoError(t, err)

	// Messages and count_tokens place the relocated caller system at the same
	// conversation index with the same derived session UUID and pinned date.
	require.Equal(t, "system", gjson.GetBytes(mWire, "messages.1.role").String())
	require.Equal(t, "system", gjson.GetBytes(cWire, "messages.1.role").String())
	require.Equal(t,
		gjson.GetBytes(mWire, "messages.1.content.0.text").String(),
		gjson.GetBytes(cWire, "messages.1.content.0.text").String(),
	)
	mUID := gjson.GetBytes(mWire, "metadata.user_id").String()
	cUID := gjson.GetBytes(cWire, "metadata.user_id").String()
	require.Equal(t, gjson.Get(mUID, "session_id").String(), gjson.Get(cUID, "session_id").String())
	require.Equal(t, anthropicHeaderSession(mReq), anthropicHeaderSession(ctReq))
	require.Equal(t, claude.GetHeaderRaw(mReq.Header, "x-claude-code-prompt-id"), claude.GetHeaderRaw(ctReq.Header, "x-claude-code-prompt-id"))
	require.NotContains(t, string(mWire), "[System Instructions]")
}

func anthropicHeaderSession(req *http.Request) string {
	return claude.GetHeaderRaw(req.Header, "X-Claude-Code-Session-Id")
}
