package provider

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// pikeway_grok_catalog_test.go covers source changes, snapshot conflicts and late observations.

type pikewayCatalogMemory struct {
	value    *Record
	conflict bool
}

func (s *pikewayCatalogMemory) GetByID(context.Context, int64) (*Record, error) {
	return CloneRecord(s.value), nil
}

func (s *pikewayCatalogMemory) SavePikewayGrokCatalog(_ context.Context, v UsageObservationVersion, previous any, next *GrokObservedModelsSnapshot) (bool, error) {
	if s.conflict {
		s.conflict = false
		return false, nil
	}
	if !MatchesCredentialVersion(s.value, v.CredentialVersion) || !reflect.DeepEqual(s.value.Extra, previous) {
		return false, nil
	}
	if s.value.Extra == nil {
		s.value.Extra = map[string]any{}
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return false, err
	}
	var snapshot map[string]any
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return false, err
	}
	s.value.Extra[GrokObservedModelsExtraKey] = snapshot
	return true, nil
}

func TestPikewayGrokCatalogSourceAndCAS(t *testing.T) {
	for _, change := range []string{"token", "subject", "base", "proxy", "extra"} {
		t.Run(change, func(t *testing.T) {
			store := &pikewayCatalogMemory{value: &Record{ID: 2, Platform: "grok", Type: "oauth", Status: "active", Credentials: map[string]any{"sub": "account", "access_token": "old", "base_url": "https://example.invalid/v1"}}, conflict: true}
			observer := &PikewayGrokCatalogObserver{Store: store, BaseURL: func(_ context.Context, v *Record) string { return v.GetCredential("base_url") }}
			_, err := observer.Query(t.Context(), store.value, func(context.Context, *Record) ([]string, error) {
				switch change {
				case "token":
					store.value.Credentials["access_token"] = "rotated"
				case "subject":
					store.value.Credentials["sub"] = "replacement"
				case "base":
					store.value.Credentials["base_url"] = "https://other.invalid/v1"
				case "proxy":
					id := int64(9)
					store.value.ProxyID = &id
				case "extra":
					store.value.Extra = map[string]any{"header_overrides": map[string]any{"x-example": "new"}}
				}
				return []string{"Custom-ID"}, nil
			}, true)
			if change == "token" {
				require.NoError(t, err)
				require.Equal(t, []string{"Custom-ID"}, ParseGrokObservedModels(store.value.Extra).Models)
			} else {
				require.ErrorIs(t, err, ErrUsageObservationChanged)
				require.Nil(t, ParseGrokObservedModels(store.value.Extra))
			}
		})
	}
}

func TestPikewayGrokCatalogLateSuccessAndFailure(t *testing.T) {
	store := &pikewayCatalogMemory{value: &Record{ID: 1, Platform: "grok", Type: "apikey", Credentials: map[string]any{"api_key": "key"}}}
	observer := &PikewayGrokCatalogObserver{Store: store, BaseURL: func(context.Context, *Record) string { return "https://example.invalid/v1" }}
	_, err := observer.Query(t.Context(), store.value, func(ctx context.Context, _ *Record) ([]string, error) {
		_, err := observer.Query(ctx, store.value, func(context.Context, *Record) ([]string, error) { return []string{"new"}, nil }, true)
		require.NoError(t, err)
		return []string{"old"}, nil
	}, true)
	require.NoError(t, err)
	snapshot := ParseGrokObservedModels(store.value.Extra)
	require.Equal(t, []string{"new"}, snapshot.Models)
	fetched := snapshot.FetchedAt
	_, err = observer.Query(t.Context(), store.value, func(context.Context, *Record) ([]string, error) { return nil, errors.New("failed") }, true)
	require.Error(t, err)
	snapshot = ParseGrokObservedModels(store.value.Extra)
	require.Equal(t, fetched, snapshot.FetchedAt)
	require.Equal(t, "failed", snapshot.LastAttempt.Status)
	require.False(t, pikewayGrokCatalogFresh(&GrokObservedModelsSnapshot{Models: []string{"old"}, FetchedAt: time.Now().Add(time.Hour).Format(time.RFC3339)}, "", time.Now()))
}
