package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/gateway/contextcache"
)

// context_cache_store.go keeps the owner and provider of explicit Gemini caches.

const contextCacheColumns = `id, public_id, api_key_id, group_id, provider_id, upstream_name, model, upstream_model, display_name, total_tokens, pricing, created_at, updated_at, expire_time`

type contextCacheStore struct{ db *sql.DB }

// NewContextCacheStore binds the shared connection pool.
func NewContextCacheStore(db *sql.DB) contextcache.Store { return &contextCacheStore{db: db} }

func (s *contextCacheStore) Create(ctx context.Context, e *contextcache.Entry) error {
	pricing, err := json.Marshal(e.Pricing)
	if err != nil {
		return err
	}
	// Expired rows are useless, and creation is rare enough to clear them here.
	err = s.db.QueryRowContext(ctx, `WITH cleared AS (DELETE FROM gemini_context_caches WHERE expire_time < NOW() - INTERVAL '1 day')
		INSERT INTO gemini_context_caches
		(public_id, api_key_id, group_id, provider_id, upstream_name, model, upstream_model, display_name, total_tokens, pricing, expire_time)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id, created_at, updated_at`,
		e.PublicID, e.APIKeyID, e.GroupID, e.ProviderID, e.UpstreamName, e.Model, e.UpstreamModel, e.DisplayName, e.Tokens, pricing, e.ExpireTime,
	).Scan(&e.ID, &e.CreatedAt, &e.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save context cache: %w", err)
	}
	return nil
}

func (s *contextCacheStore) Get(ctx context.Context, apiKeyID, groupID int64, publicID string) (*contextcache.Entry, error) {
	entry, err := scanContextCache(s.db.QueryRowContext(ctx, `SELECT `+contextCacheColumns+` FROM gemini_context_caches
		WHERE public_id = $1 AND api_key_id = $2 AND group_id = $3 AND expire_time > NOW()`, publicID, apiKeyID, groupID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, contextcache.ErrNotFound
	}
	return entry, err
}

func (s *contextCacheStore) List(ctx context.Context, apiKeyID, groupID, before int64, limit int) ([]*contextcache.Entry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+contextCacheColumns+` FROM gemini_context_caches
		WHERE api_key_id = $1 AND group_id = $2 AND expire_time > NOW() AND ($3::bigint <= 0 OR id < $3)
		ORDER BY id DESC LIMIT $4`, apiKeyID, groupID, before, limit)
	if err != nil {
		return nil, fmt.Errorf("list context caches: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*contextcache.Entry
	for rows.Next() {
		entry, err := scanContextCache(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

func (s *contextCacheStore) Lock(ctx context.Context, e *contextcache.Entry, lease time.Duration) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE gemini_context_caches SET change_until = NOW() + $3 * INTERVAL '1 second'
		WHERE id = $1 AND expire_time = $2 AND (change_until IS NULL OR change_until < NOW())`, e.ID, e.ExpireTime, lease.Seconds())
	if err != nil {
		return false, fmt.Errorf("lock context cache: %w", err)
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (s *contextCacheStore) Unlock(ctx context.Context, e *contextcache.Entry) error {
	err := s.db.QueryRowContext(ctx, `UPDATE gemini_context_caches SET change_until = NULL, expire_time = $2, updated_at = NOW()
		WHERE id = $1 RETURNING updated_at`, e.ID, e.ExpireTime).Scan(&e.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return contextcache.ErrNotFound
	}
	return err
}

func (s *contextCacheStore) Delete(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM gemini_context_caches WHERE id = $1`, id)
	return err
}

func scanContextCache(row interface{ Scan(...any) error }) (*contextcache.Entry, error) {
	var e contextcache.Entry
	var pricing []byte
	if err := row.Scan(&e.ID, &e.PublicID, &e.APIKeyID, &e.GroupID, &e.ProviderID, &e.UpstreamName, &e.Model, &e.UpstreamModel,
		&e.DisplayName, &e.Tokens, &pricing, &e.CreatedAt, &e.UpdatedAt, &e.ExpireTime); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(pricing, &e.Pricing); err != nil {
		return nil, fmt.Errorf("decode context cache pricing: %w", err)
	}
	return &e, nil
}
