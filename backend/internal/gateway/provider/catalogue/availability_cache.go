package catalogue

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/provider"
)

// availability_cache.go keeps rejection diagnosis from querying the database
// once per rejected request.
// Diagnosis only runs after selection found no provider, so clients retrying
// against an empty pool would otherwise turn every attempt into a candidate
// query. The result merely chooses between an unknown model and temporary
// unavailability, and a configuration fix shows up within a few seconds.

// Diagnosis cache limits. Entries are keyed by group and platform list, which
// callers cannot invent, so the entry bound only guards against growth from
// deleted groups.
const (
	availabilityCacheTTL        = 5 * time.Second
	availabilityCacheMaxEntries = 1024
	availabilityReadTimeout     = 10 * time.Second
)

// CachedAvailabilityProviders shares short-lived candidate reads between
// diagnoses. Failed reads are returned to their waiters and never retained.
type CachedAvailabilityProviders struct {
	source  AvailabilityProviders           // underlying persistent reader
	mu      sync.Mutex                      // entries and loads lock
	loads   map[string]*availabilityLoad    // reads in progress
	entries map[string]availabilityCacheRow // group and platform results
}

// availabilityCacheRow is one retained candidate read.
type availabilityCacheRow struct {
	records   []provider.Record // immutable shared candidates
	expiresAt time.Time         // exclusive reuse deadline
}

// availabilityLoad is one read in progress. Its result fields are written
// before done closes and stay unchanged afterwards.
type availabilityLoad struct {
	done    chan struct{}     // closed after the read ends
	records []provider.Record // candidates read
	err     error             // read failure
}

// NewCachedAvailabilityProviders wraps a nonnil source with an empty cache.
func NewCachedAvailabilityProviders(source AvailabilityProviders) *CachedAvailabilityProviders {
	return &CachedAvailabilityProviders{source: source, loads: make(map[string]*availabilityLoad), entries: make(map[string]availabilityCacheRow)}
}

// ListModelAvailabilityCandidates returns retained candidates or reads them
// once for all concurrent callers of the same filters. A canceled caller stops
// waiting without ending the shared read. Every caller receives its own record copies whose maps
// stay read-only.
func (c *CachedAvailabilityProviders) ListModelAvailabilityCandidates(ctx context.Context, group *int64, platforms []string, grouped bool) ([]provider.Record, error) {
	id := int64(0)
	if group != nil {
		id = *group
	}
	key := fmt.Sprintf("%d|%t|%t|%q", id, group == nil, grouped, platforms)
	c.mu.Lock()
	if row, ok := c.entries[key]; ok && time.Now().Before(row.expiresAt) {
		c.mu.Unlock()
		return slices.Clone(row.records), nil
	}
	load, running := c.loads[key]
	if !running {
		load = &availabilityLoad{done: make(chan struct{})}
		c.loads[key] = load
		go c.read(context.WithoutCancel(ctx), key, load, group, slices.Clone(platforms), grouped)
	}
	c.mu.Unlock()
	select {
	case <-load.done:
		return slices.Clone(load.records), load.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// read completes load from the source and retains a successful result.
func (c *CachedAvailabilityProviders) read(ctx context.Context, key string, load *availabilityLoad, group *int64, platforms []string, grouped bool) {
	ctx, cancel := context.WithTimeout(ctx, availabilityReadTimeout)
	defer cancel()
	load.records, load.err = c.source.ListModelAvailabilityCandidates(ctx, group, platforms, grouped)
	c.mu.Lock()
	defer c.mu.Unlock()
	if load.err == nil {
		c.store(key, load.records)
	}
	delete(c.loads, key)
	close(load.done)
}

// store retains one result, dropping expired entries when the map is full and
// everything when none has expired. The caller holds the lock.
func (c *CachedAvailabilityProviders) store(key string, records []provider.Record) {
	now := time.Now()
	if len(c.entries) >= availabilityCacheMaxEntries {
		for existing, row := range c.entries {
			if !now.Before(row.expiresAt) {
				delete(c.entries, existing)
			}
		}
		if len(c.entries) >= availabilityCacheMaxEntries {
			clear(c.entries)
		}
	}
	c.entries[key] = availabilityCacheRow{records: records, expiresAt: now.Add(availabilityCacheTTL)}
}
