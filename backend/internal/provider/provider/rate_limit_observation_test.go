package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/upstream/usageview"
)

// openAI429SnapshotRepo captures provider limits, quota patches, and observed
// plan writes for tests.
type openAI429SnapshotRepo struct {
	providercore.HealthStore       // unimplemented provider health methods
	rateLimitedID            int64 // latest limited provider identifier
	// updatedExtra retains the quota patch supplied to UpdateExtra. Sequential
	// assertions share its map values with the caller.
	updatedExtra   map[string]any
	bulkUpdatedIDs []int64 // copied observed-plan target identifiers
	// bulkUpdatedPayload retains the captured update value for plan assertions.
	// Its credential map remains shared with the calling observation.
	bulkUpdatedPayload providercore.ProviderBulkUpdate
}

// openAI429Store combines health, session-window, and plan writes needed by the
// observer fixture.
type openAI429Store interface {
	providercore.HealthStore        // provider health observation methods
	providercore.SessionWindowStore // Anthropic session-window observation methods
	providercore.OpenAIPlanWriter   // observed OpenAI plan methods
}

// rateLimit429ProviderRepoStub captures the count and deadline of fallback
// provider cooldown writes.
type rateLimit429ProviderRepoStub struct {
	providercore.HealthStore           // unimplemented provider health methods
	rateLimitCalls           int       // observed cooldown write count
	lastRateLimitID          int64     // latest limited provider identifier
	lastRateLimitReset       time.Time // latest provider cooldown deadline
}

// anthropic429Store records provider cooldowns and rejected session windows.
type anthropic429Store struct {
	rateLimit429ProviderRepoStub               // captures provider cooldown writes
	providercore.SessionWindowStore            // unimplemented session-window methods
	sessionEnd                      *time.Time // latest rejected session end
}

// TestHandle429_OpenAIPersistsCodexSnapshotImmediately supplies exhausted short
// and weekly header windows. Observe429 must persist both canonical quota
// measurements together with the provider's selected cooldown write.
func TestHandle429_OpenAIPersistsCodexSnapshotImmediately(t *testing.T) {
	repo := &openAI429SnapshotRepo{}
	svc := newOpenAI429Observer(repo)
	provider := &providercore.Record{ID: 123, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth}

	headers := http.Header{}
	headers.Set("x-codex-primary-used-percent", "100")
	headers.Set("x-codex-primary-reset-after-seconds", "604800")
	headers.Set("x-codex-primary-window-minutes", "10080")
	headers.Set("x-codex-secondary-used-percent", "100")
	headers.Set("x-codex-secondary-reset-after-seconds", "18000")
	headers.Set("x-codex-secondary-window-minutes", "300")

	svc.Observe429(context.Background(), provider, headers, nil)

	if repo.rateLimitedID != provider.ID {
		t.Fatalf("rateLimitedID = %d, want %d", repo.rateLimitedID, provider.ID)
	}
	if len(repo.updatedExtra) == 0 {
		t.Fatal("expected codex snapshot to be persisted on 429")
	}
	if got := repo.updatedExtra["codex_5h_used_percent"]; got != 100.0 {
		t.Fatalf("codex_5h_used_percent = %v, want 100", got)
	}
	if got := repo.updatedExtra["codex_7d_used_percent"]; got != 100.0 {
		t.Fatalf("codex_7d_used_percent = %v, want 100", got)
	}
}

// TestHandle429_OpenAISyncsObservedPlanType changes a stored plus plan through
// a usage-limit error body. The bulk write and local credentials must carry the
// observed free plan alongside the captured provider cooldown target.
func TestHandle429_OpenAISyncsObservedPlanType(t *testing.T) {
	repo := &openAI429SnapshotRepo{}
	svc := newOpenAI429Observer(repo)
	provider := &providercore.Record{
		ID:          124,
		Platform:    capability.PlatformOpenAI,
		Type:        capability.ProviderTypeOAuth,
		Credentials: map[string]any{"plan_type": "plus"},
	}
	body := []byte(`{"error":{"type":"usage_limit_reached","message":"limit reached","plan_type":"free","resets_at":1777283883}}`)

	svc.Observe429(context.Background(), provider, http.Header{}, body)

	require.Equal(t, []int64{provider.ID}, repo.bulkUpdatedIDs)
	require.Equal(t, "free", repo.bulkUpdatedPayload.Credentials["plan_type"])
	require.Equal(t, "free", provider.Credentials["plan_type"])
	require.Equal(t, provider.ID, repo.rateLimitedID)
}

// TestHandle429OllamaCloudUsesFullWindow waits for the reset of a full window in
// the last usage reading instead of the short fallback.
func TestHandle429OllamaCloudUsesFullWindow(t *testing.T) {
	repo := &rateLimit429ProviderRepoStub{}
	observer := &RateLimitObserver{Health: providercore.NewHealthService(repo, providercore.HealthOptions{})}
	reset := time.Now().Add(3 * time.Hour)
	provider := &providercore.Record{ID: 5, Platform: capability.PlatformOllamaCloud, Type: capability.ProviderTypeAPIKey, Extra: map[string]any{
		providercore.OllamaCloudUsageSnapshotExtraKey: &providercore.OllamaCloudUsageSnapshot{Status: providercore.OllamaCloudUsageStatusOK, Data: &usageview.OllamaCloudUsageData{
			FiveHour: &usageview.OllamaCloudUsageWindow{UsedPercent: 100, ResetAt: &reset},
		}},
	}}
	observer.Observe429(t.Context(), provider, http.Header{}, []byte(`{"error":"too many requests"}`))
	require.Equal(t, 1, repo.rateLimitCalls)
	require.True(t, reset.Equal(repo.lastRateLimitReset))
}

// TestHandle429_FallbackUsesDBSeconds supplies a 429 without reset data and a
// twelve-second database setting. The observer must write one cooldown whose
// deadline follows that configured interval.
func TestHandle429_FallbackUsesDBSeconds(t *testing.T) {
	providerRepo := &rateLimit429ProviderRepoStub{}
	settingRepo := newCooldownSettingsStore()
	data, err := json.Marshal(providercore.RateLimit429CooldownSettings{Enabled: true, CooldownSeconds: 12})
	require.NoError(t, err)
	settingRepo.data[providercore.SettingKeyRateLimit429CooldownSettings] = string(data)

	settingSvc := providercore.NewRuntimeSettings(settingRepo, errCooldownSettingMissing)
	svc := &RateLimitObserver{Health: providercore.NewHealthService(providerRepo, providercore.HealthOptions{RateLimit429Settings: settingSvc.GetRateLimit429CooldownSettings})}

	provider := &providercore.Record{ID: 42, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth}
	before := time.Now()
	svc.Observe429(context.Background(), provider, http.Header{}, []byte(`{"error":{"type":"rate_limit_error","message":"slow down"}}`))
	after := time.Now()

	require.Equal(t, 1, providerRepo.rateLimitCalls)
	require.Equal(t, int64(42), providerRepo.lastRateLimitID)
	require.True(t, !providerRepo.lastRateLimitReset.Before(before.Add(12*time.Second)) && !providerRepo.lastRateLimitReset.After(after.Add(12*time.Second)))
}

// TestObserve429_FollowsRetryAfter covers platforms without a reset format of
// their own. A wait longer than any quota window falls back to five seconds.
func TestObserve429_FollowsRetryAfter(t *testing.T) {
	for _, platform := range []string{capability.PlatformOpenAI, capability.PlatformKimi, capability.PlatformDeepseek, capability.PlatformGemini} {
		for retryAfter, want := range map[string]time.Duration{"90": 90 * time.Second, "99999999": 5 * time.Second, "soon": 5 * time.Second} {
			repo := &rateLimit429ProviderRepoStub{}
			svc := &RateLimitObserver{Health: providercore.NewHealthService(repo, providercore.HealthOptions{})}
			svc.Observe429(context.Background(), &providercore.Record{ID: 7, Platform: platform, Type: capability.ProviderTypeAPIKey}, http.Header{"Retry-After": {retryAfter}}, []byte(`{"error":{"message":"slow down"}}`))
			require.Equal(t, 1, repo.rateLimitCalls)
			require.WithinDuration(t, time.Now().Add(want), repo.lastRateLimitReset, 2*time.Second, "%s %s", platform, retryAfter)
		}
	}
}

// TestHandle429_FallbackDisabledSkipsLocalMark disables fallback despite a
// configured twelve-second duration. A no-reset 429 must produce no provider
// cooldown write when the enabled flag is false.
func TestHandle429_FallbackDisabledSkipsLocalMark(t *testing.T) {
	providerRepo := &rateLimit429ProviderRepoStub{}
	settingRepo := newCooldownSettingsStore()
	data, err := json.Marshal(providercore.RateLimit429CooldownSettings{Enabled: false, CooldownSeconds: 12})
	require.NoError(t, err)
	settingRepo.data[providercore.SettingKeyRateLimit429CooldownSettings] = string(data)

	settingSvc := providercore.NewRuntimeSettings(settingRepo, errCooldownSettingMissing)
	svc := &RateLimitObserver{Health: providercore.NewHealthService(providerRepo, providercore.HealthOptions{RateLimit429Settings: settingSvc.GetRateLimit429CooldownSettings})}

	provider := &providercore.Record{ID: 43, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth}
	svc.Observe429(context.Background(), provider, http.Header{}, []byte(`{"error":{"type":"rate_limit_error","message":"slow down"}}`))

	require.Zero(t, providerRepo.rateLimitCalls)
}

// TestHandle429_AnthropicNoResetTimeUsesFallbackCooldown supplies an Extra
// usage required response without reset headers. Anthropic handling must use
// the enabled database duration for its provider cooldown.
func TestHandle429_AnthropicNoResetTimeUsesFallbackCooldown(t *testing.T) {
	providerRepo := &rateLimit429ProviderRepoStub{}
	settingRepo := newCooldownSettingsStore()
	data, err := json.Marshal(providercore.RateLimit429CooldownSettings{Enabled: true, CooldownSeconds: 12})
	require.NoError(t, err)
	settingRepo.data[providercore.SettingKeyRateLimit429CooldownSettings] = string(data)

	settingSvc := providercore.NewRuntimeSettings(settingRepo, errCooldownSettingMissing)
	svc := &RateLimitObserver{Health: providercore.NewHealthService(providerRepo, providercore.HealthOptions{RateLimit429Settings: settingSvc.GetRateLimit429CooldownSettings})}

	provider := &providercore.Record{ID: 45, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth}
	before := time.Now()
	svc.Observe429(context.Background(), provider, http.Header{}, []byte(`{"error":{"type":"rate_limit_error","message":"Extra usage required"}}`))
	after := time.Now()

	require.Equal(t, 1, providerRepo.rateLimitCalls)
	require.Equal(t, int64(45), providerRepo.lastRateLimitID)
	require.True(t, !providerRepo.lastRateLimitReset.Before(before.Add(12*time.Second)) && !providerRepo.lastRateLimitReset.After(after.Add(12*time.Second)))
}

// TestHandle429_AnthropicNoResetTimeFallbackDisabledSkipsMark disables the
// no-reset cooldown for Anthropic. An Extra usage required response must leave
// captured provider limit writes at zero.
func TestHandle429_AnthropicNoResetTimeFallbackDisabledSkipsMark(t *testing.T) {
	providerRepo := &rateLimit429ProviderRepoStub{}
	settingRepo := newCooldownSettingsStore()
	data, err := json.Marshal(providercore.RateLimit429CooldownSettings{Enabled: false, CooldownSeconds: 12})
	require.NoError(t, err)
	settingRepo.data[providercore.SettingKeyRateLimit429CooldownSettings] = string(data)

	settingSvc := providercore.NewRuntimeSettings(settingRepo, errCooldownSettingMissing)
	svc := &RateLimitObserver{Health: providercore.NewHealthService(providerRepo, providercore.HealthOptions{RateLimit429Settings: settingSvc.GetRateLimit429CooldownSettings})}

	provider := &providercore.Record{ID: 46, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth}
	svc.Observe429(context.Background(), provider, http.Header{}, []byte(`{"error":{"type":"rate_limit_error","message":"Extra usage required"}}`))

	require.Zero(t, providerRepo.rateLimitCalls)
}

// TestHandle429_FallbackUsesDefaultSecondsWhenSettingServiceMissing omits the
// settings service when a Gemini 429 has no reset data. Health must write one
// provider cooldown ending five seconds after observation.
func TestHandle429_FallbackUsesDefaultSecondsWhenSettingServiceMissing(t *testing.T) {
	providerRepo := &rateLimit429ProviderRepoStub{}
	svc := &RateLimitObserver{Health: providercore.NewHealthService(providerRepo, providercore.HealthOptions{})}

	provider := &providercore.Record{ID: 44, Platform: capability.PlatformGemini, Type: capability.ProviderTypeAPIKey}
	before := time.Now()
	svc.Observe429(context.Background(), provider, http.Header{}, []byte(`{"error":{"message":"slow down"}}`))
	after := time.Now()

	require.Equal(t, 1, providerRepo.rateLimitCalls)
	require.Equal(t, int64(44), providerRepo.lastRateLimitID)
	require.True(t, !providerRepo.lastRateLimitReset.Before(before.Add(5*time.Second)) && !providerRepo.lastRateLimitReset.After(after.Add(5*time.Second)))
}

// TestObserve429_AnthropicCooldownFollowsRejectedQuota separates request-rate
// limits and overage rejections, which end within seconds for the shared
// account, from exhausted quota windows, which last until their reset.
func TestObserve429_AnthropicCooldownFollowsRejectedQuota(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	unix := func(after time.Duration) string { return strconv.FormatInt(now.Add(after).Unix(), 10) }
	const (
		prefix   = "anthropic-ratelimit-unified-"
		fallback = 5 * time.Second
		monthEnd = 20 * 24 * time.Hour
	)
	tests := []struct {
		name    string
		headers map[string]string
		want    time.Duration // cooldown measured from the observation
		session time.Duration // rejected session end; zero expects no write
	}{
		{
			name: "per-minute limit uses Retry-After while both windows have quota",
			headers: map[string]string{
				"Retry-After": "20", prefix + "5h-status": "allowed", prefix + "5h-utilization": "0.4", prefix + "5h-reset": unix(3 * time.Hour),
				prefix + "7d-status": "allowed", prefix + "7d-utilization": "0.3", prefix + "7d-reset": unix(90 * time.Hour), prefix + "reset": unix(3 * time.Hour),
			},
			want: 20 * time.Second,
		},
		{
			name:    "per-minute limit uses Retry-After over an unlabelled aggregate reset",
			headers: map[string]string{"Retry-After": "20", prefix + "reset": unix(3 * time.Hour)},
			want:    20 * time.Second,
		},
		{
			name: "per-minute limit without Retry-After uses the configured cooldown",
			headers: map[string]string{
				prefix + "5h-utilization": "0.95", prefix + "5h-reset": unix(3 * time.Hour),
				prefix + "7d-utilization": "0.80", prefix + "7d-reset": unix(90 * time.Hour),
			},
			want: fallback,
		},
		{
			name: "malformed Retry-After uses the configured cooldown",
			headers: map[string]string{
				"Retry-After": "soon", prefix + "5h-utilization": "0.4", prefix + "5h-reset": unix(3 * time.Hour),
				prefix + "7d-utilization": "0.3", prefix + "7d-reset": unix(90 * time.Hour),
			},
			want: fallback,
		},
		{
			name:    "zero Retry-After uses the configured cooldown",
			headers: map[string]string{"Retry-After": "0"},
			want:    fallback,
		},
		{
			name: "overage rejection ignores the billing period and its Retry-After",
			headers: map[string]string{
				"Retry-After": "1728000", prefix + "status": "rejected", prefix + "representative-claim": "overage",
				prefix + "overage-status": "rejected", prefix + "overage-reset": unix(monthEnd), prefix + "reset": unix(monthEnd),
			},
			want: fallback,
		},
		{
			name: "overage rejection near the month end keeps healthy windows available",
			headers: map[string]string{
				prefix + "status": "rejected", prefix + "representative-claim": "overage", prefix + "overage-reset": unix(48 * time.Hour), prefix + "reset": unix(48 * time.Hour),
				prefix + "5h-status": "allowed", prefix + "5h-reset": unix(3 * time.Hour), prefix + "7d-status": "allowed_warning", prefix + "7d-reset": unix(90 * time.Hour),
			},
			want: fallback,
		},
		{
			name:    "aggregate reset past every quota window is not a recovery time",
			headers: map[string]string{prefix + "reset": unix(monthEnd)},
			want:    fallback,
		},
		{
			name: "exhausted session window lasts until its reset despite a short Retry-After",
			headers: map[string]string{
				"Retry-After": "20", prefix + "5h-status": "rejected", prefix + "5h-reset": unix(3 * time.Hour),
				prefix + "7d-utilization": "0.3", prefix + "7d-reset": unix(90 * time.Hour),
			},
			want: 3 * time.Hour, session: 3 * time.Hour,
		},
		{
			name: "exhausted weekly window lasts until its reset when only its status says so",
			headers: map[string]string{
				prefix + "5h-status": "allowed", prefix + "5h-reset": unix(3 * time.Hour),
				prefix + "7d-status": "rejected", prefix + "7d-reset": unix(90 * time.Hour),
			},
			want: 90 * time.Hour, session: 3 * time.Hour,
		},
		{
			name: "disabled overage does not hide an exhausted window",
			headers: map[string]string{
				prefix + "status": "rejected", prefix + "representative-claim": "five_hour", prefix + "overage-status": "rejected", prefix + "overage-disabled-reason": "org_level_disabled",
				prefix + "5h-utilization": "1.0", prefix + "5h-reset": unix(3 * time.Hour), prefix + "reset": unix(3 * time.Hour),
			},
			want: 3 * time.Hour, session: 3 * time.Hour,
		},
		{
			name: "exhausted window with a malformed reset uses the aggregate reset",
			headers: map[string]string{
				"Retry-After": "20", prefix + "5h-status": "rejected", prefix + "5h-reset": "later", prefix + "reset": unix(3 * time.Hour),
			},
			want: 3 * time.Hour, session: 3 * time.Hour,
		},
		{
			name:    "rejected aggregate status keeps its reset over Retry-After",
			headers: map[string]string{"Retry-After": "20", prefix + "status": "rejected", prefix + "representative-claim": "seven_day", prefix + "reset": unix(90 * time.Hour)},
			want:    90 * time.Hour, session: 90 * time.Hour,
		},
		{
			name:    "resets without any window evidence keep the earlier endpoint",
			headers: map[string]string{prefix + "5h-reset": unix(3 * time.Hour), prefix + "7d-reset": unix(90 * time.Hour)},
			want:    3 * time.Hour, session: 3 * time.Hour,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := &anthropic429Store{}
			svc := &RateLimitObserver{Health: providercore.NewHealthService(store, providercore.HealthOptions{SessionWindows: store})}
			headers := http.Header{}
			for name, value := range tc.headers {
				headers.Set(name, value)
			}

			svc.Observe429(t.Context(), &providercore.Record{ID: 47, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth}, headers, nil)

			require.Equal(t, 1, store.rateLimitCalls)
			require.WithinDuration(t, now.Add(tc.want), store.lastRateLimitReset, 3*time.Second)
			if tc.session == 0 {
				require.Nil(t, store.sessionEnd)
				return
			}
			require.NotNil(t, store.sessionEnd)
			require.WithinDuration(t, now.Add(tc.session), *store.sessionEnd, time.Second)
		})
	}
}

// SetRateLimited captures the provider ID targeted by the cooldown write.
func (r *openAI429SnapshotRepo) SetRateLimited(_ context.Context, id int64, _ time.Time) error {
	r.rateLimitedID = id
	return nil
}

// UpdateExtra retains the supplied quota patch for sequential assertions. The
// map remains shared with the caller, and the fixture reports successful
// storage without merging it into a record.
func (r *openAI429SnapshotRepo) UpdateExtra(_ context.Context, _ int64, updates map[string]any) error {
	r.updatedExtra = updates
	return nil
}

// BulkUpdate copies target IDs and retains the supplied update value for plan
// assertions. Its nested credential map remains shared, and the returned count
// equals the number of supplied IDs.
func (r *openAI429SnapshotRepo) BulkUpdate(_ context.Context, ids []int64, updates providercore.ProviderBulkUpdate) (int64, error) {
	r.bulkUpdatedIDs = append([]int64(nil), ids...)
	r.bulkUpdatedPayload = updates
	return int64(len(ids)), nil
}

// newOpenAI429Observer builds production health and quota parsing around repo.
// The same repository supplies health, session-window, and observed-plan
// writes, allowing tests to inspect each captured observation effect.
func newOpenAI429Observer(repo openAI429Store) *RateLimitObserver {
	return &RateLimitObserver{Health: providercore.NewHealthService(repo, providercore.HealthOptions{SessionWindows: repo}), Plans: repo}
}

// UpdateSessionWindow panics because these OpenAI-only fixtures expect no
// session-window write.
func (*openAI429SnapshotRepo) UpdateSessionWindow(context.Context, int64, *time.Time, *time.Time, string) error {
	panic("unexpected session window")
}

// SetRateLimited counts and captures the fallback provider ID and reset
// deadline.
func (r *rateLimit429ProviderRepoStub) SetRateLimited(_ context.Context, id int64, resetAt time.Time) error {
	r.rateLimitCalls++
	r.lastRateLimitID = id
	r.lastRateLimitReset = resetAt
	return nil
}

// UpdateSessionWindow captures the end of the rejected session window.
func (s *anthropic429Store) UpdateSessionWindow(_ context.Context, _ int64, _, end *time.Time, _ string) error {
	s.sessionEnd = end
	return nil
}
