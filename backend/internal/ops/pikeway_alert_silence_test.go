package ops

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// pikeway_alert_silence_test.go covers blank scopes, rule-owned filters and missing rules.

type pikewaySilenceRepo struct {
	opsRepoMock
	rules   []*OpsAlertRule
	seen    *OpsAlertSilence
	queried bool
}

func (r *pikewaySilenceRepo) ListAlertRules(context.Context) ([]*OpsAlertRule, error) {
	return r.rules, nil
}

func (r *pikewaySilenceRepo) CreateAlertSilence(_ context.Context, input *OpsAlertSilence) (*OpsAlertSilence, error) {
	r.seen = input
	return input, nil
}

func (r *pikewaySilenceRepo) IsAlertSilenced(_ context.Context, _ int64, platform string, group *int64, region *string, _ time.Time) (bool, error) {
	r.queried = true
	return platform == "" && group == nil && region == nil, nil
}

func TestPikewayRuleSilenceScope(t *testing.T) {
	for _, filtered := range []bool{false, true} {
		filters := map[string]any{}
		if filtered {
			filters = map[string]any{"platform": "openai", "group_id": float64(42), "region": "west"}
		}
		repo := &pikewaySilenceRepo{rules: []*OpsAlertRule{{ID: 7, Filters: filters}}}
		svc := &OpsService{opsRepo: repo}
		input := &OpsAlertSilence{RuleID: 7, Platform: "wrong", Until: time.Now().Add(time.Hour)}
		got, err := svc.CreateAlertSilence(t.Context(), input)
		require.NoError(t, err)
		require.Equal(t, "wrong", input.Platform)
		if filtered {
			require.Equal(t, "openai", got.Platform)
			require.EqualValues(t, 42, *got.GroupID)
			require.Equal(t, "west", *got.Region)
		} else {
			require.Empty(t, got.Platform)
			require.Nil(t, got.GroupID)
			ok, err := svc.IsAlertSilenced(t.Context(), 7, "", nil, nil, time.Now())
			require.NoError(t, err)
			require.True(t, ok)
			require.True(t, repo.queried)
		}
	}
	_, err := (&OpsService{opsRepo: &pikewaySilenceRepo{}}).CreateAlertSilence(t.Context(), &OpsAlertSilence{RuleID: 7, Until: time.Now()})
	require.Error(t, err)
}
