package rediscache

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
	"github.com/TokenFlux/TokenRouter/internal/scheduler"
	"github.com/TokenFlux/TokenRouter/internal/scheduler/rediscache/codec"
)

// coolingProviderSource returns fixed group members.
type coolingProviderSource struct {
	scheduler.SnapshotProviderSource                    // unused source methods
	records                          []*provider.Record // configured group members
}

// ListSchedulableByGroupIDAndPlatform returns all members, as a snapshot does.
func (s coolingProviderSource) ListSchedulableByGroupIDAndPlatform(context.Context, int64, string) ([]scheduler.SnapshotProvider, error) {
	out := make([]scheduler.SnapshotProvider, 0, len(s.records))
	for _, record := range s.records {
		out = append(out, codec.WrapRecord(record))
	}
	return out, nil
}

// TestListProvidersChecksCooldownOnRead keeps a cooling provider in the snapshot
// and expects it to be selectable as soon as its pause has ended.
func TestListProvidersChecksCooldownOnRead(t *testing.T) {
	record := func(id int64, reset time.Time) *provider.Record {
		return &provider.Record{ID: id, Platform: capability.PlatformOpenAI, Type: capability.ProviderTypeOAuth, Status: provider.StatusActive, Schedulable: true, RateLimitResetAt: &reset}
	}
	source := coolingProviderSource{records: []*provider.Record{record(1, time.Now().Add(time.Hour)), record(2, time.Now().Add(-time.Second))}}
	reader := NewSnapshotReader(scheduler.NewSnapshotService(nil, nil, source, nil, nil))
	group := int64(5)

	listed, _, err := reader.ListProviders(context.Background(), &group, capability.PlatformOpenAI, false)

	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, int64(2), listed[0].ID)
}
