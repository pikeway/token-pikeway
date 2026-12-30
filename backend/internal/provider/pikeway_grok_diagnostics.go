package provider

import (
	"context"
	"slices"
	"strings"
	"time"
)

// pikeway_grok_diagnostics.go projects advisory catalog trust for administrator
// reads. It neither mutates model rules nor participates in request admission.

// PikewayGrokDiagnostics contains no credentials, endpoint or scope fingerprint.
// Historical IDs remain available without asserting current absence.
type PikewayGrokDiagnostics struct {
	State       string                     `json:"state"`
	Models      []string                   `json:"models"`
	FetchedAt   string                     `json:"fetched_at,omitempty"`
	ExpiresAt   string                     `json:"expires_at,omitempty"`
	LastAttempt *PikewayGrokCatalogAttempt `json:"last_attempt,omitempty"`
}

// PikewayGrokDiagnostics reports only saved source observations. No remote
// request, token refresh or persistence occurs when reading this view.
func (s *ModelSyncService) PikewayGrokDiagnostics(ctx context.Context, value *Record) *PikewayGrokDiagnostics {
	if s == nil || value == nil || !value.IsGrok() {
		return nil
	}
	scope := ""
	if s.GrokObserver != nil {
		scope = pikewayGrokCatalogScope(value, s.GrokObserver.BaseURL(ctx, value))
	}
	return EvaluatePikewayGrokDiagnostics(ParseGrokObservedModels(value.Extra), scope, time.Now())
}

// EvaluatePikewayGrokDiagnostics leaves legacy, future-dated and failed-only
// observations unknown. Only a scoped success can be fresh, stale or changed.
func EvaluatePikewayGrokDiagnostics(snapshot *GrokObservedModelsSnapshot, scope string, now time.Time) *PikewayGrokDiagnostics {
	result := &PikewayGrokDiagnostics{State: "unknown", Models: []string{}}
	if snapshot == nil {
		return result
	}
	result.Models = slices.Clone(snapshot.Models)
	if result.Models == nil {
		result.Models = []string{}
	}
	result.FetchedAt = snapshot.FetchedAt
	if snapshot.LastAttempt != nil {
		attempt := *snapshot.LastAttempt
		attempt.Scope = ""
		result.LastAttempt = &attempt
	}
	fetched, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(snapshot.FetchedAt))
	if err != nil || fetched.After(now) {
		return result
	}
	result.ExpiresAt = fetched.Add(GrokObservedModelsTTL).UTC().Format(time.RFC3339Nano)
	if scope == "" || snapshot.Scope == "" || len(snapshot.Models) == 0 {
		return result
	}
	if snapshot.Scope != scope {
		result.State = "source_changed"
		return result
	}
	result.State = "fresh"
	if now.Sub(fetched) >= GrokObservedModelsTTL {
		result.State = "stale"
	}
	return result
}
