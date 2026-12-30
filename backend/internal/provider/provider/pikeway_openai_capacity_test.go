package provider

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// pikeway_openai_capacity_test.go checks overload rule precedence, exact model
// scope, diagnostic isolation and storage failure behavior through health.Apply.

func TestPikewayOpenAICapacityRules(t *testing.T) {
	for _, tc := range []struct {
		name, scope, model, keyword, platform string
		disabled, writeFails, want            bool
	}{
		{name: "explicit_model", scope: "model", model: "vendor/gpt-test-2026", keyword: "overloaded", want: true},
		{name: "write_failure", scope: "model", model: "gpt-test", keyword: "overloaded", writeFails: true, want: true},
		{name: "provider_rule", scope: "provider", model: "gpt-test", keyword: "overloaded"},
		{name: "implicit_scope", model: "gpt-test", keyword: "overloaded"},
		{name: "no_model", scope: "model", keyword: "overloaded"},
		{name: "blank_model", scope: "model", model: "  ", keyword: "overloaded"},
		{name: "unmatched", scope: "model", model: "gpt-test", keyword: "not present"},
		{name: "disabled", scope: "model", model: "gpt-test", keyword: "overloaded", disabled: true},
		{name: "output_keyword", scope: "model", model: "gpt-test", keyword: "private"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &modelNotFoundProviderRepoStub{}
			if tc.writeFails {
				store.modelRateLimitErr = errors.New("unavailable")
			}
			svc := &OpenAIResponseHealth{Health: newModelHealthObserver(store), Runtime: providercore.NewRuntimeBlockState(time.Now)}
			value := &providercore.Record{ID: 891, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth, Credentials: map[string]any{
				"temp_unschedulable_enabled": !tc.disabled,
				"temp_unschedulable_rules":   []any{map[string]any{"error_code": 503, "keywords": []any{tc.keyword}, "duration_minutes": 3, "scope": tc.scope}},
			}}
			body := []byte(`{"response":{"error":{"code":"server_is_overloaded","message":"overloaded","metadata":"private"},"output":"private"},"instructions":"private"}`)
			before := time.Now()
			d := svc.Apply(context.Background(), value, OpenAIResponseHealthInput{Observation: HealthObservation{Status: 503, Body: body, EffectiveModel: "untrusted-fallback"}, Models: []string{tc.model}, Transient: true})
			require.Equal(t, tc.want, d.StopScheduling)
			require.Zero(t, store.tempCalls)
			require.False(t, svc.Runtime.Blocked(value.ID, nil))
			if tc.want {
				require.Len(t, store.modelRateLimitCalls, 1)
				call := store.modelRateLimitCalls[0]
				require.Equal(t, tc.model, call.scope)
				require.WithinRange(t, call.resetAt, before.Add(3*time.Minute), time.Now().Add(3*time.Minute))
				require.Contains(t, call.reason, "overloaded")
				require.NotContains(t, call.reason, "private")
			} else {
				require.Empty(t, store.modelRateLimitCalls)
			}
		})
	}
}

func TestPikewayCapacityRuleOrderAndPlatform(t *testing.T) {
	for _, platform := range []string{capability.PlatformOpenAI, capability.PlatformDeepseek} {
		store := &modelNotFoundProviderRepoStub{}
		svc := &OpenAIResponseHealth{Health: newModelHealthObserver(store), Runtime: providercore.NewRuntimeBlockState(time.Now)}
		value := &providercore.Record{ID: 892, Platform: platform, Type: capability.ProviderTypeAPIKey, Credentials: map[string]any{
			"temp_unschedulable_enabled": true,
			"temp_unschedulable_rules": []any{
				map[string]any{"error_code": 503, "keywords": []any{"overloaded"}, "duration_minutes": 3, "scope": "provider"},
				map[string]any{"error_code": 503, "keywords": []any{"overloaded"}, "duration_minutes": 3, "scope": "model"},
			},
		}}
		matched := svc.ApplyTempRules(context.Background(), value, 503, []byte(`{"error":{"code":"server_is_overloaded","message":"overloaded"}}`), "gpt-test")
		require.Equal(t, platform != capability.PlatformOpenAI, matched)
		require.Empty(t, store.modelRateLimitCalls)
		if platform == capability.PlatformOpenAI {
			require.Zero(t, store.tempCalls)
		} else {
			require.Equal(t, 1, store.tempCalls)
		}
	}
}

func TestPikewayUsageLimitWithoutReset(t *testing.T) {
	for _, body := range []string{`{"error":{"type":"usage_limit_reached"}}`, `{"response":{"error":{"code":"usage_limit_reached"}}}`} {
		state := providercore.NewRuntimeBlockState(time.Now)
		value := &providercore.Record{ID: 893, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth}
		require.True(t, state.RetryWindowActive(value.ID))
		kind, reset := ClassifyOpenAI429(nil, []byte(body))
		require.Equal(t, providercore.OpenAI429UsageLimit, kind)
		require.Nil(t, reset)
		require.False(t, CanRetryOpenAI429(state, value, nil, []byte(body)))
		clock := &response429Clock{}
		state = providercore.NewRuntimeBlockState(clock.Now)
		require.True(t, state.RetryWindowActive(value.ID))
		svc := &OpenAIResponseHealth{Runtime: state, Health: &UpstreamHealth{Core: providercore.NewHealthService(nil, providercore.HealthOptions{RateLimit429Settings: func(context.Context) (*providercore.RateLimit429CooldownSettings, error) {
			return &providercore.RateLimit429CooldownSettings{Enabled: true, CooldownSeconds: 17}, nil
		}})}}
		svc.markOAuth429(context.Background(), value, nil, []byte(body))
		require.True(t, state.Blocked(value.ID, nil))
		require.False(t, svc.RetryOAuth429(value, http.StatusTooManyRequests, false, nil, []byte(body)))
		clock.Set(time.Now().Add(16 * time.Second))
		require.True(t, state.Blocked(value.ID, nil))
		clock.Set(time.Now().Add(18 * time.Second))
		require.False(t, state.Blocked(value.ID, nil))
	}
	value := &providercore.Record{ID: 894, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth}
	require.True(t, CanRetryOpenAI429(providercore.NewRuntimeBlockState(time.Now), value, nil, []byte(`{"error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"usage_limit_reached"}}`)))
}
