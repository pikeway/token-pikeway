package rediscache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/redis/go-redis/v9"

	"github.com/TokenFlux/TokenRouter/internal/upstream/anthropic"
)

// pikeway_fingerprint.go publishes one Redis initialization winner and refreshes
// existing snapshots without replacing another ClientID or resurrecting expired
// identity. The existing key namespace, JSON format, and seven-day TTL remain.

var (
	_ anthropic.FingerprintAtomicCache = (*FingerprintStore)(nil)

	pikewayRefreshFingerprint = redis.NewScript(`
local current = redis.call('GET', KEYS[1])
if not current then return 0 end
local ok, fp = pcall(cjson.decode, current)
if not ok or type(fp) ~= 'table' or type(fp.ClientID) ~= 'string' or not string.find(fp.ClientID, '%S') then return -1 end
if fp.ClientID ~= ARGV[1] then return -2 end
redis.call('SET', KEYS[1], ARGV[2], 'PX', ARGV[3])
return 1
`)
)

func (c *FingerprintStore) pikewayGetFingerprint(ctx context.Context, providerID int64) (*anthropic.Fingerprint, error) {
	val, err := c.rdb.Get(ctx, fingerprintKey(providerID)).Result()
	if errors.Is(err, redis.Nil) {
		// Preserve redis.Nil compatibility for existing direct adapter consumers.
		return nil, errors.Join(anthropic.ErrFingerprintMissing, err)
	}
	if err != nil {
		return nil, fmt.Errorf("read fingerprint: %w", err)
	}
	var fp anthropic.Fingerprint
	if err := json.Unmarshal([]byte(val), &fp); err != nil {
		return nil, fmt.Errorf("decode fingerprint: %w", err)
	}
	if strings.TrimSpace(fp.ClientID) == "" {
		return nil, anthropic.ErrFingerprintInvalid
	}
	return &fp, nil
}

// InitializeFingerprint uses SET NX so independent processes return the stored
// winner. Failure to read a losing candidate's winner is an error, never grounds
// for returning that candidate or issuing an unconditional replacement write.
func (c *FingerprintStore) InitializeFingerprint(ctx context.Context, providerID int64, fp *anthropic.Fingerprint) (*anthropic.Fingerprint, error) {
	if fp == nil || strings.TrimSpace(fp.ClientID) == "" {
		return nil, anthropic.ErrFingerprintInvalid
	}
	val, err := json.Marshal(fp)
	if err != nil {
		return nil, err
	}
	created, err := c.rdb.SetNX(ctx, fingerprintKey(providerID), val, FingerprintTTL).Result()
	if err != nil {
		return nil, fmt.Errorf("initialize fingerprint: %w", err)
	}
	if created {
		winner := *fp
		return &winner, nil
	}
	return c.GetFingerprint(ctx, providerID)
}

// RefreshFingerprint atomically checks the existing ClientID and renews its
// snapshot/TTL. An expired key stays absent until confirmed initialization; a
// different identity or corrupt data is never overwritten by a stale refresh.
func (c *FingerprintStore) RefreshFingerprint(ctx context.Context, providerID int64, fp *anthropic.Fingerprint) error {
	if fp == nil || strings.TrimSpace(fp.ClientID) == "" {
		return anthropic.ErrFingerprintInvalid
	}
	val, err := json.Marshal(fp)
	if err != nil {
		return err
	}
	result, err := pikewayRefreshFingerprint.Run(ctx, c.rdb, []string{fingerprintKey(providerID)}, fp.ClientID, string(val), FingerprintTTL.Milliseconds()).Int()
	if err != nil {
		return fmt.Errorf("refresh fingerprint: %w", err)
	}
	switch result {
	case 1:
		return nil
	case 0:
		return anthropic.ErrFingerprintMissing
	case -1:
		return anthropic.ErrFingerprintInvalid
	default:
		return anthropic.ErrFingerprintIdentityConflict
	}
}
