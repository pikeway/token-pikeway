package pikeway

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

type resetProviderStub struct{ record provider.Record }

func (s resetProviderStub) GetByID(context.Context, int64) (*provider.Record, error) {
	return &s.record, nil
}

func queryClaudeReset(t *testing.T, record provider.Record, status int, reply string) (*ClaudeResetCredits, bool, error) {
	t.Helper()
	sent := false
	s := NewClaudeResetService(resetProviderStub{record}, resetTestToken, func(_ context.Context, _, _, path string, body []byte) (int, []byte, error) {
		sent = true
		require.Equal(t, claudeResetUsagePath, path)
		require.Empty(t, body)
		return status, []byte(reply), nil
	}, nil, nil, nil)
	s.now = func() time.Time { return time.Date(2026, 9, 25, 0, 0, 0, 0, time.UTC) }
	credits, err := s.Query(t.Context(), 1)
	return credits, sent, err
}

func claudeResetRecord() provider.Record {
	return provider.Record{
		ID: 1, Platform: capability.PlatformAnthropic, Type: capability.ProviderTypeOAuth,
		Credentials: map[string]any{"scope": "user:profile user:inference"},
	}
}

func TestClaudeResetQuery(t *testing.T) {
	r, _, err := queryClaudeReset(t, claudeResetRecord(), 200, `{"cedar_ember":{"eligible":true,"at_limit":false,"next_grant_id":"launch","grants":[
		{"id":"launch","resets_left":2,"usable_now":true,"use_requires_limit":false,"ends_at":"2026-10-22T00:00:00Z","clears":["five_hour"],"percent_used":{"five_hour":65},"blocking":[]},
		{"id":"later","clears":["five_hour"],"resets_left":1,"usable_now":true,"use_requires_limit":false}]}}`)
	require.NoError(t, err)
	require.Equal(t, 2, r.AvailableCount)
	require.True(t, r.Credits[0].Redeemable)
	require.False(t, r.Credits[1].Redeemable)
	raw, err := json.Marshal(r)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "launch") // grant IDs stay in the service
}

func TestClaudeResetQueryStopsBeforeTheNetwork(t *testing.T) {
	proxyID := int64(3)
	for name, change := range map[string]func(*provider.Record){
		"no profile scope": func(r *provider.Record) { r.Credentials = nil },
		"api key":          func(r *provider.Record) { r.Type = capability.ProviderTypeAPIKey },
		"other platform":   func(r *provider.Record) { r.Platform = capability.PlatformOpenAI },
		"proxy not loaded": func(r *provider.Record) { r.ProxyID = &proxyID },
	} {
		t.Run(name, func(t *testing.T) {
			record := claudeResetRecord()
			change(&record)
			_, sent, err := queryClaudeReset(t, record, 200, `{}`)
			require.Error(t, err)
			require.False(t, sent)
		})
	}
	s := NewClaudeResetService(resetProviderStub{claudeResetRecord()}, func(context.Context, *provider.Record) (string, error) {
		return "", errors.New("private")
	}, nil, nil, nil, nil)
	_, err := s.Query(t.Context(), 1)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private")
}

func TestClaudeResetMalformedAndAbsent(t *testing.T) {
	for _, body := range []string{`{}`, `{"five_hour":{},"cedar_ember":null}`, `{"cedar_ember":{"eligible":true}}`, `{"error":{"message":"private upstream data"}}`, `not json`} {
		t.Run(body, func(t *testing.T) {
			r, _, err := queryClaudeReset(t, claudeResetRecord(), 200, body)
			if body == `{}` || strings.Contains(body, `"cedar_ember":null`) {
				require.NoError(t, err)
				require.Empty(t, r.Credits)
				return
			}
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private upstream data")
		})
	}
	_, _, err := queryClaudeReset(t, claudeResetRecord(), 403, `{}`)
	require.Error(t, err)
}

func TestClaudeResetPastCooldownIsCleared(t *testing.T) {
	now := time.Now()
	past := now.Add(-time.Minute)
	no := false
	g := claudeResetGrant{ID: "grant", ResetsLeft: 1, UsableNow: true, UseRequiresLimit: &no, Clears: []string{"five_hour"}}
	r := projectClaudeResetCredits(&claudeResetBlock{Eligible: true, NextGrantID: g.ID, CooldownUntil: &past, Grants: []claudeResetGrant{g}}, now)
	require.Nil(t, r.CooldownUntil)
	require.Equal(t, 1, r.AvailableCount)
	future := now.Add(time.Hour)
	r = projectClaudeResetCredits(&claudeResetBlock{Eligible: true, NextGrantID: g.ID, CooldownUntil: &future, Grants: []claudeResetGrant{g}}, now)
	require.Equal(t, &future, r.CooldownUntil)
}

func TestClaudeResetEligibilityFailClosed(t *testing.T) {
	now := time.Now()
	past := now.Add(-time.Minute)
	future := now.Add(time.Hour)
	no := false
	base := claudeResetGrant{ID: "grant", ResetsLeft: 1, UsableNow: true, UseRequiresLimit: &no, Clears: []string{"five_hour"}}
	for _, name := range []string{"paused", "expired", "future", "cooldown", "requires-limit", "blocking", "ineligible", "spent", "not-next"} {
		t.Run(name, func(t *testing.T) {
			g := base
			b := &claudeResetBlock{Eligible: true, NextGrantID: g.ID}
			switch name {
			case "paused":
				g.Paused = true
			case "expired":
				g.EndsAt = &past
			case "future":
				g.StartsAt = &future
			case "cooldown":
				b.CooldownUntil = &future
			case "requires-limit":
				g.UseRequiresLimit = nil
			case "blocking":
				g.Blocking = []string{"seven_day"}
			case "ineligible":
				b.Eligible = false
			case "spent":
				g.ResetsLeft = 0
			case "not-next":
				b.NextGrantID = "other"
			}
			b.Grants = []claudeResetGrant{g}
			r := projectClaudeResetCredits(b, now)
			require.Zero(t, r.AvailableCount)
		})
	}
}
