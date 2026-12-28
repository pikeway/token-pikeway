package pikeway

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/routing"
)

type profitGroups struct{}

func (profitGroups) GetByIDLite(_ context.Context, id int64) (*routing.Group, error) {
	if id != 1 {
		return nil, nil
	}
	return &routing.Group{ID: 1}, nil
}

func TestProfitControlRules(t *testing.T) {
	ctx := t.Context()
	now := time.Unix(1000, 0)
	settings := &gateSettings{values: map[string]string{}}
	s := &ProfitControlService{groups: profitGroups{}, settings: settings, now: func() time.Time { return now }}
	on := func(want float64) {
		t.Helper()
		got, enabled := s.Deduction(ctx, 1)
		require.True(t, enabled)
		require.InDelta(t, want, got, 1e-12)
	}
	off := func() {
		t.Helper()
		_, enabled := s.Deduction(ctx, 1)
		require.False(t, enabled)
	}

	off()
	for _, bad := range []ProfitControlRule{{MinMargin: -0.1}, {SafetyBuffer: -0.1}, {MinMargin: 0.6, SafetyBuffer: 0.4}, {MinMargin: math.NaN()}, {MinMargin: math.Inf(1)}} {
		bad.Enabled = true
		require.ErrorIs(t, s.SetRule(ctx, 1, bad), ErrProfitControlRule)
	}
	require.ErrorIs(t, s.SetRule(ctx, 2, ProfitControlRule{Enabled: true}), ErrProfitControlGroup)
	require.NoError(t, s.SetRule(ctx, 1, ProfitControlRule{Enabled: true, MinMargin: 0.2, SafetyBuffer: 0.05}))
	on(0.25)

	// Switching off keeps the numbers for later.
	require.NoError(t, s.SetRule(ctx, 1, ProfitControlRule{MinMargin: 0.2, SafetyBuffer: 0.05}))
	off()
	require.JSONEq(t, `{"1":{"enabled":false,"min_margin":0.2,"safety_buffer":0.05}}`, settings.values[SettingKeyProfitControl])

	// Another process's change is picked up, and stays in force while the setting cannot be read.
	settings.values[SettingKeyProfitControl] = `{"1":{"enabled":true,"min_margin":0.5}}`
	now = now.Add(time.Minute)
	on(0.5)
	settings.err = errors.New("down")
	now = now.Add(time.Minute)
	on(0.5)
	require.Error(t, s.SetRule(ctx, 1, ProfitControlRule{}))
}
