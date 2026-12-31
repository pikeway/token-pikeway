package selection

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/apikey"
	"github.com/TokenFlux/TokenRouter/internal/billing"
	"github.com/TokenFlux/TokenRouter/internal/config"
	"github.com/TokenFlux/TokenRouter/internal/egress"
	gatewayhttp "github.com/TokenFlux/TokenRouter/internal/gateway/httpapi"
	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry/logging"
	providercore "github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing"
	"github.com/TokenFlux/TokenRouter/internal/routing/accessview"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	schedulercore "github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// session_family_scenario_test.go follows a conversation and the sessions it
// spawns through selection in basic and advanced groups.

const (
	familyParentProvider = int64(39101) // served the parent, ranked last
	familyPoolProvider   = int64(39102) // first choice of the pool
)

// familyScenario is one group whose pool prefers familyPoolProvider.
type familyScenario struct {
	groupID  int64
	mode     accessview.GroupSchedulerType
	cache    *schedulerTestGatewayCache
	selector *Compatible
}

// newFamilyScenario builds the group. enabled is the stored setting, empty when
// the administrator never saved it, and full makes the parent provider busy.
func newFamilyScenario(mode accessview.GroupSchedulerType, enabled string, full bool) familyScenario {
	groupID := int64(102010)
	target := func(id int64, priority int) gatewayprovider.ExecutionProvider {
		return gatewayprovider.ExecutionProvider{Record: providercore.Record{
			LoadLocation: time.LoadLocation, ID: id, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth,
			Status: billing.StatusActive, Schedulable: true, Concurrency: 1, Priority: priority, GroupIDs: []int64{groupID},
			Credentials: map[string]any{"model_whitelist": []string{"*"}, "access_token": "token", "plan_type": "team"},
		}}
	}
	providers := []gatewayprovider.ExecutionProvider{target(familyParentProvider, 10), target(familyPoolProvider, 0)}
	cache := &schedulerTestGatewayCache{sessionBindings: map[string]int64{}, deletedSessions: map[string]int{}}
	// One candidate keeps the weighted draw of advanced groups deterministic.
	settings := &advancedSchedulerSettingRepoStub{values: map[string]string{schedulercore.SettingKeyAdvancedSchedulerLBTopK: "1"}}
	if enabled != "" {
		settings.values[schedulercore.SettingKeySessionParentAffinityEnabled] = enabled
	}
	selector := newCompatibleSelectionForTest(CompatibleDependencies{
		Reads: Reads{Providers: schedulerGroupAwareOpenAIProviderRepo{schedulerTestOpenAIProviderRepo{providers: providers}}},
		Shared: Shared{
			Cache:      cache,
			Parameters: schedulercore.NewParameters(schedulercore.NewSettingsRuntime(schedulercore.Diagnostics{}), settings, diagnosticParameterDefaults(&config.Config{})),
			Concurrency: schedulercore.NewConcurrencyService(schedulerTestConcurrencyCache{
				acquireResults: map[int64]bool{familyParentProvider: !full, familyPoolProvider: true},
			}, schedulercore.Diagnostics{Logf: logging.LegacyPrintf, Event: logging.Event}),
		},
	}, newSchedulerTestOpenAIWSV2Config())
	return familyScenario{groupID: groupID, mode: mode, cache: cache, selector: selector}
}

// request resolves the session of body as an ingress does.
func (s familyScenario) request(keyID int64, body string) context.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set("api_key", &apikey.APIKey{ID: keyID})
	gatewayhttp.ResolveClientSession(c, []byte(body))
	ctx := requeststate.WithGroup(context.Background(), &routing.Group{ID: s.groupID, SchedulerType: s.mode, Status: billing.StatusActive, Hydrated: true})
	return gatewayhttp.WithSessionFamily(ctx, c)
}

// choose selects a provider for the session bound under hash.
func (s familyScenario) choose(t *testing.T, ctx context.Context, hash string) (int64, string) {
	t.Helper()
	selection, decision, err := s.selector.SelectProviderWithScheduler(ctx, &s.groupID, "", hash, "gpt-5.6", nil, egress.OpenAIUpstreamTransportAny, false)
	require.NoError(t, err)
	require.NotNil(t, selection)
	if selection.ReleaseFunc != nil {
		selection.ReleaseFunc()
	}
	require.False(t, selection.PreserveStickyBinding)
	return selection.Provider.Record.ID, decision.Layer
}

// TestSessionFamily_ChildFollowsParentProvider serves a parent on the provider
// the pool would choose last. Only a new session of the same API key that names
// this parent follows it, and only when the administrator allows it.
func TestSessionFamily_ChildFollowsParentProvider(t *testing.T) {
	const parent, child = `{"session_id":"parent-1"}`, `{"session_id":"child-1","parent_session_id":"parent-1"}`
	tests := map[string]struct {
		setting string // stored setting value
		body    string // request of the new session
		keyID   int64
		own     int64 // existing binding of the session
		full    bool  // the parent provider has no free slot
		follows bool
	}{
		"enabled":                 {setting: "true", body: child, keyID: 7, follows: true},
		"root when no parent hit": {setting: "true", body: `{"session_id":"c","parent_session_id":"unknown","root_session_id":"parent-1"}`, keyID: 7, follows: true},
		"never saved":             {setting: "", body: child, keyID: 7},
		"disabled":                {setting: "false", body: child, keyID: 7},
		"other API key":           {setting: "true", body: child, keyID: 8},
		"no parent":               {setting: "true", body: `{"session_id":"child-1"}`, keyID: 7},
		"own binding":             {setting: "true", body: child, keyID: 7, own: familyPoolProvider},
		"parent provider full":    {setting: "true", body: child, keyID: 7, full: true},
	}
	for _, mode := range []accessview.GroupSchedulerType{accessview.GroupSchedulerTypeBasic, accessview.GroupSchedulerTypeAdvanced} {
		for name, test := range tests {
			t.Run(string(mode)+"/"+name, func(t *testing.T) {
				s := newFamilyScenario(mode, test.setting, test.full)
				require.NoError(t, s.selector.RememberSessionFamily(s.request(7, parent), &s.groupID, familyParentProvider))
				if test.setting != "true" {
					require.Empty(t, s.cache.sessionBindings, "a disabled setting must not write")
				}
				if test.own > 0 {
					s.cache.sessionBindings["openai:child"] = test.own
				}

				id, layer := s.choose(t, s.request(test.keyID, test.body), "child")
				if !test.follows {
					require.Equal(t, familyPoolProvider, id)
					require.NotEqual(t, schedulercore.OpenAIProviderScheduleLayerParentSession, layer)
					return
				}
				require.Equal(t, familyParentProvider, id)
				require.Equal(t, schedulercore.OpenAIProviderScheduleLayerParentSession, layer)
				require.Equal(t, familyParentProvider, s.cache.sessionBindings["openai:child"], "the child takes the binding")

				// The next turn of the child stays by its own binding.
				id, layer = s.choose(t, s.request(test.keyID, test.body), "child")
				require.Equal(t, familyParentProvider, id)
				require.NotEqual(t, schedulercore.OpenAIProviderScheduleLayerParentSession, layer)
			})
		}
	}
}
