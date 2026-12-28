package pikeway

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/routing"
)

type gateSettings struct {
	values map[string]string
	err    error
}

func (s *gateSettings) GetMultiple(context.Context, []string) (map[string]string, error) {
	return s.values, s.err
}

func (s *gateSettings) Set(_ context.Context, k, v string) error {
	s.values[k] = v
	return nil
}

type gateGroups []routing.Group

func (g gateGroups) ListActive(context.Context) ([]routing.Group, error) { return g, nil }

func TestAntigravityGateModes(t *testing.T) {
	ctx := t.Context()
	now := time.Unix(1000, 0)
	settings := &gateSettings{values: map[string]string{}}
	s := &AntigravityGateService{
		groups:   gateGroups{{ID: 1}},
		settings: settings, now: func() time.Time { return now },
	}
	require.Equal(t, AntigravityGateOff, s.Mode(ctx, 1))
	require.ErrorIs(t, s.SetMode(ctx, 1, "on"), ErrAntigravityGateMode)
	require.ErrorIs(t, s.SetMode(ctx, 2, AntigravityGateBlock), ErrAntigravityGateGroup)
	require.NoError(t, s.SetMode(ctx, 1, AntigravityGateBlock))
	require.Equal(t, AntigravityGateBlock, s.Mode(ctx, 1))
	require.JSONEq(t, `{"1":"block"}`, settings.values[SettingKeyAntigravityClientGate])

	// An unreadable setting keeps the last modes, and is never overwritten.
	now = now.Add(time.Minute)
	settings.err = errors.New("down")
	require.Equal(t, AntigravityGateBlock, s.Mode(ctx, 1))
	require.Error(t, s.SetMode(ctx, 1, AntigravityGateOff))

	// Another process's change is picked up after the cache expires.
	settings.err = nil
	settings.values[SettingKeyAntigravityClientGate] = `{"1":"log"}`
	require.Equal(t, AntigravityGateBlock, s.Mode(ctx, 1))
	now = now.Add(time.Minute)
	require.Equal(t, AntigravityGateLog, s.Mode(ctx, 1))
	require.NoError(t, s.SetMode(ctx, 1, AntigravityGateOff))
	require.Equal(t, AntigravityGateOff, s.Mode(ctx, 1))
}
