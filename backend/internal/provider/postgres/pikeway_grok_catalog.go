package postgres

import (
	"context"
	"encoding/json"

	dbent "github.com/TokenFlux/TokenRouter/ent"
	postgresinfra "github.com/TokenFlux/TokenRouter/internal/infra/postgres"
	"github.com/TokenFlux/TokenRouter/internal/provider"
)

// pikeway_grok_catalog.go atomically compares source credentials and the previous
// catalog snapshot before publishing an observation and its scheduler event.

// SavePikewayGrokCatalog prevents stale fetches and concurrent observations from
// overwriting one another. The caller rereads and merges after a CAS conflict.
func (r *ProviderStore) SavePikewayGrokCatalog(ctx context.Context, version provider.UsageObservationVersion, previous any, next *provider.GrokObservedModelsSnapshot) (bool, error) {
	payload, err := json.Marshal(next)
	if err != nil {
		return false, err
	}
	before, err := json.Marshal(previous)
	if err != nil {
		return false, err
	}
	predicate, values, err := usageObservationPredicate(version, 4, false)
	if err != nil {
		return false, err
	}
	args := append([]any{version.ID, string(payload), string(before)}, values...)
	return r.runStateUpdateWithOutbox(ctx, version.ID, stateSyncDetachedAfterCommit, func(ctx context.Context, _ *dbent.Client, exec postgresinfra.Executor) (bool, error) {
		return execAffectsRow(ctx, exec, `UPDATE providers
SET extra = COALESCE(extra, '{}'::jsonb) || jsonb_build_object('grok_observed_models', $2::jsonb), version = version + 1, updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL
AND COALESCE(extra, '{}'::jsonb) = COALESCE(NULLIF($3::jsonb, 'null'::jsonb), '{}'::jsonb) AND `+predicate, args...)
	})
}
