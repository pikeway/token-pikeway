package selection

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// request_filtered_test.go verifies group-scoped alternate candidate pre-exclusion.

type filteredCandidateRepo struct {
	Providers
	providers []gatewayprovider.ExecutionProvider
	err       error
	platform  string
}

func (r *filteredCandidateRepo) ListSchedulableByGroupIDAndPlatform(_ context.Context, _ int64, platform string) ([]gatewayprovider.ExecutionProvider, error) {
	r.platform = platform
	return r.providers, r.err
}

func TestPrepareOpenAIRequestFilteredRetry(t *testing.T) {
	groupID := int64(3132)
	mk := func(id int64, baseURL string, mutate func(*provider.Record)) gatewayprovider.ExecutionProvider {
		rec := provider.Record{
			ID: id, Name: baseURL, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeAPIKey,
			Status: provider.StatusActive, Schedulable: true, GroupIDs: []int64{groupID},
			Credentials: map[string]any{"api_key": "k", "base_url": baseURL, "pool_mode": true},
		}
		if mutate != nil {
			mutate(&rec)
		}
		return *gatewayprovider.NewExecutionProvider(&rec)
	}
	trusted := []string{"a.example", "b.example", "c.example"}

	t.Run("different host survives and others excluded", func(t *testing.T) {
		repo := &filteredCandidateRepo{providers: []gatewayprovider.ExecutionProvider{
			mk(1, "https://a.example", nil),
			mk(2, "https://A.example:8443/v1", nil), // same hostname despite different port
			mk(3, "https://untrusted.example", nil),
			mk(4, "https://b.example", nil),
			mk(5, "https://c.example", func(r *provider.Record) { r.Extra = map[string]any{"openai_passthrough": true} }),
			mk(6, "https://c.example", func(r *provider.Record) {
				r.Extra = map[string]any{"openai_text_route_mode": "force_chat_completions"}
			}),
		}}
		s := &Compatible{providerRepo: repo}
		excluded := map[int64]struct{}{}
		ok := s.PrepareOpenAIRequestFilteredRetry(context.Background(), &groupID, "gpt-5.1", "a.example", trusted, excluded)
		require.True(t, ok)
		require.Equal(t, capability.PlatformOpenAI, repo.platform)
		require.Contains(t, excluded, int64(1))
		require.Contains(t, excluded, int64(2))
		require.Contains(t, excluded, int64(3))
		require.NotContains(t, excluded, int64(4))
		require.Contains(t, excluded, int64(5))
		require.Contains(t, excluded, int64(6))
	})

	t.Run("no alternate returns false", func(t *testing.T) {
		repo := &filteredCandidateRepo{providers: []gatewayprovider.ExecutionProvider{
			mk(1, "https://a.example", nil),
			mk(4, "https://b.example", func(r *provider.Record) { delete(r.Credentials, "pool_mode") }),
		}}
		s := &Compatible{providerRepo: repo}
		require.False(t, s.PrepareOpenAIRequestFilteredRetry(context.Background(), &groupID, "gpt-5.1", "a.example", trusted, map[int64]struct{}{}))
	})

	t.Run("group mismatch excluded", func(t *testing.T) {
		other := mk(4, "https://b.example", nil)
		other.Record.GroupIDs = []int64{999}
		s := &Compatible{providerRepo: &filteredCandidateRepo{providers: []gatewayprovider.ExecutionProvider{mk(1, "https://a.example", nil), other}}}
		excluded := map[int64]struct{}{}
		require.False(t, s.PrepareOpenAIRequestFilteredRetry(context.Background(), &groupID, "gpt-5.1", "a.example", trusted, excluded))
		require.Contains(t, excluded, int64(4))
	})

	t.Run("repo error and nil group fail closed", func(t *testing.T) {
		s := &Compatible{providerRepo: &filteredCandidateRepo{err: errors.New("db unavailable")}}
		require.False(t, s.PrepareOpenAIRequestFilteredRetry(context.Background(), &groupID, "gpt-5.1", "a.example", trusted, map[int64]struct{}{}))
		require.False(t, s.PrepareOpenAIRequestFilteredRetry(context.Background(), nil, "gpt-5.1", "a.example", trusted, map[int64]struct{}{}))
	})
}
