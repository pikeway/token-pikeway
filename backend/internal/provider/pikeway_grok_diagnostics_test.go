package provider

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// pikeway_grok_diagnostics_test.go verifies trust states and administrator-safe projection.

func TestEvaluatePikewayGrokDiagnostics(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ name, scope, savedScope, fetched, want string }{
		{"fresh", "same", "same", now.Add(-time.Hour).Format(time.RFC3339), "fresh"},
		{"stale", "same", "same", now.Add(-GrokObservedModelsTTL).Format(time.RFC3339), "stale"},
		{"changed", "new", "old", now.Add(-time.Hour).Format(time.RFC3339), "source_changed"},
		{"legacy", "same", "", now.Add(-time.Hour).Format(time.RFC3339), "unknown"},
		{"future", "same", "same", now.Add(time.Hour).Format(time.RFC3339), "unknown"},
		{"invalid", "same", "same", "invalid", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := &GrokObservedModelsSnapshot{Models: []string{"Custom-ID"}, FetchedAt: tc.fetched, PikewayGrokCatalogMetadata: PikewayGrokCatalogMetadata{Scope: tc.savedScope, LastAttempt: &PikewayGrokCatalogAttempt{Scope: "private-fingerprint", Status: "failed"}}}
			result := EvaluatePikewayGrokDiagnostics(snapshot, tc.scope, now)
			require.Equal(t, tc.want, result.State)
			require.Equal(t, []string{"Custom-ID"}, result.Models)
			encoded, err := json.Marshal(result)
			require.NoError(t, err)
			require.NotContains(t, string(encoded), "private-fingerprint")
			result.Models[0] = "mutated"
			require.Equal(t, "Custom-ID", snapshot.Models[0])
			require.Equal(t, "private-fingerprint", snapshot.LastAttempt.Scope)
		})
	}
	require.Equal(t, "unknown", EvaluatePikewayGrokDiagnostics(nil, "same", now).State)
	require.Equal(t, "unknown", EvaluatePikewayGrokDiagnostics(&GrokObservedModelsSnapshot{PikewayGrokCatalogMetadata: PikewayGrokCatalogMetadata{LastAttempt: &PikewayGrokCatalogAttempt{Status: "failed"}}}, "same", now).State)
}
