package pikeway

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

var codexResetOn = map[string]any{provider.PikewayCodexResetEnabledKey: true, provider.PikewayCodexReset5hDisabledKey: true}

// codexResetStub plays the database, OpenAI and the follow-up work.
type codexResetStub struct {
	claudePlanRepoStub
	used    float64
	credits []openai.OpenAIRateLimitResetCreditDetail
	queries int
	uses    [][2]string // credit, request ID
	fail    error
	code    string
	now     time.Time
}

func (s *codexResetStub) GetByID(context.Context, int64) (*provider.Record, error) {
	copied := s.accounts[0]
	return &copied, nil
}

func (s *codexResetStub) QueryUsage(context.Context, int64) (*openai.OpenAIQuotaUsage, error) {
	s.queries++
	return &openai.OpenAIQuotaUsage{
		RateLimit: &openai.OpenAIRateLimit{
			PrimaryWindow:   &openai.OpenAIRateLimitWindow{UsedPercent: 100, LimitWindowSeconds: 5 * 3600, ResetAfterSeconds: 600},
			SecondaryWindow: &openai.OpenAIRateLimitWindow{UsedPercent: s.used, LimitWindowSeconds: 7 * 86400, ResetAfterSeconds: 86400},
		},
		RateLimitResetCredits: &openai.OpenAIRateLimitResetCredits{AvailableCount: len(s.credits), Credits: s.credits},
	}, nil
}

func (s *codexResetStub) CachePostResetSnapshot(ctx context.Context, id int64, usage *openai.OpenAIQuotaUsage) error {
	return s.UpdateExtra(ctx, id, provider.BuildOpenAIAutoResetUsageUpdates(usage, s.now))
}

func (s *codexResetStub) ResetCreditTargeted(_ context.Context, _ int64, credit, request string) (*openai.OpenAIQuotaResetResult, error) {
	s.uses = append(s.uses, [2]string{credit, request})
	return &openai.OpenAIQuotaResetResult{Code: s.code, WindowsReset: 2}, s.fail
}

func (s *codexResetStub) ResetTargeted(ctx context.Context, id int64, reset func(context.Context, int64) (*openai.OpenAIQuotaResetResult, error)) (*provider.OpenAIQuotaResetOutcome, error) {
	result, err := reset(ctx, id)
	if err != nil {
		return nil, err
	}
	return &provider.OpenAIQuotaResetOutcome{OpenAIQuotaResetResult: *result}, nil
}

func (s *codexResetStub) state(t *testing.T) codexResetState {
	t.Helper()
	return codexResetStateOf(&s.accounts[0])
}

func newCodexResetStub(extra map[string]any) (*codexResetStub, *CodexAutoReset) {
	stub := &codexResetStub{used: 100, now: time.Now().Truncate(time.Second)}
	stub.credits = []openai.OpenAIRateLimitResetCreditDetail{
		{ID: "late", ExpiresAt: stub.now.Add(72 * time.Hour).Format(time.RFC3339)},
		{ID: "gone", ExpiresAt: stub.now.Add(-time.Hour).Format(time.RFC3339)},
		{ID: "soon", ExpiresAt: stub.now.Add(24 * time.Hour).Format(time.RFC3339)},
	}
	stub.accounts = []provider.Record{{ID: 1, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth, Status: provider.StatusActive, Schedulable: true, Extra: map[string]any{
		"codex_7d_used_percent": 100.0, "codex_7d_reset_at": stub.now.Add(24 * time.Hour).Format(time.RFC3339),
	}}}
	for k, v := range extra {
		stub.accounts[0].Extra[k] = v
	}
	job := NewCodexAutoReset(stub, stub, stub)
	job.now = func() time.Time { return stub.now }
	return stub, job
}

func (s *codexResetStub) round(job *CodexAutoReset, after time.Duration) {
	s.now = s.now.Add(after)
	job.runOnce(context.Background())
}

func TestCodexAutoResetIsOffUnlessSwitchedOn(t *testing.T) {
	for name, extra := range map[string]map[string]any{
		"unset": {}, "text": {provider.PikewayCodexResetEnabledKey: "true"},
		"no window":         {provider.PikewayCodexResetEnabledKey: true, provider.PikewayCodexReset5hDisabledKey: true, provider.PikewayCodexReset7dDisabledKey: true},
		"customer switched": {provider.PikewayCodexResetEnabledKey: true, provider.PikewayUserOffExtraKey: true},
	} {
		stub, job := newCodexResetStub(extra)
		stub.round(job, 0)
		require.Zero(t, stub.queries, name)
	}
	stub, job := newCodexResetStub(codexResetOn)
	stub.accounts[0].Schedulable = false
	stub.round(job, 0)
	require.Zero(t, stub.queries, "paused")
}

func TestCodexAutoResetUsesTheCreditThatEndsFirst(t *testing.T) {
	stub, job := newCodexResetStub(codexResetOn)
	stub.round(job, 0)
	require.Len(t, stub.uses, 1)
	require.Equal(t, "soon", stub.uses[0][0])
	state := stub.state(t)
	require.Equal(t, []string{"success", "7d"}, []string{state.Status, state.TriggerWindow})
	raw, err := json.Marshal(stub.accounts[0].Extra)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "soon", "the credit's ID is never stored")

	// Usage still reads 100%: do not burn the next credit on it.
	stub.credits = stub.credits[:1]
	stub.round(job, 10*time.Minute)
	require.Len(t, stub.uses, 1)
	require.Equal(t, "RECENTLY_RESET", stub.state(t).ErrorCode)
	stub.round(job, time.Hour)
	require.Len(t, stub.uses, 2)
}

func TestCodexAutoResetRetriesTheSameCredit(t *testing.T) {
	stub, job := newCodexResetStub(codexResetOn)
	stub.fail = errors.New("timeout")
	stub.round(job, 0)
	require.Equal(t, "failed", stub.state(t).Status)
	stub.round(job, time.Minute)
	require.Len(t, stub.uses, 1, "waits before the retry")
	job = NewCodexAutoReset(stub, stub, stub) // restarted
	job.now = func() time.Time { return stub.now }
	stub.round(job, time.Minute)
	require.Len(t, stub.uses, 2)
	require.Equal(t, stub.uses[0], stub.uses[1], "same credit, same request ID")

	stub.credits = stub.credits[:1] // the first request did get through
	stub.round(job, 5*time.Minute)
	require.Len(t, stub.uses, 2)
	require.Equal(t, "PREVIOUS_RESET_UNCONFIRMED", stub.state(t).ErrorCode)
	stub.round(job, 2*time.Hour)
	require.Len(t, stub.uses, 2, "an unconfirmed reset never unlocks a different credit merely with time")
	require.Equal(t, "PREVIOUS_RESET_UNCONFIRMED", stub.state(t).ErrorCode)
}

func TestCodexAutoResetChecksLiveUsageFirst(t *testing.T) {
	stub, job := newCodexResetStub(codexResetOn)
	stub.used = 40
	stub.round(job, 0)
	require.Equal(t, 1, stub.queries)
	require.Empty(t, stub.uses, "the 5 h window is at 100% but switched off")
	require.Equal(t, "available", stub.state(t).Status)

	stub, job = newCodexResetStub(codexResetOn)
	stub.credits = nil
	stub.round(job, 0)
	stub.round(job, time.Minute)
	require.Equal(t, 1, stub.queries)
	require.Equal(t, "no_credit", stub.state(t).Status)

	stub, job = newCodexResetStub(codexResetOn)
	stub.code = "no_credit"
	stub.round(job, 0)
	require.Equal(t, "no_credit", stub.state(t).Status)
}
