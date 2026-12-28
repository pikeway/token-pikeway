package catalogue

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/routing/capability"
)

// countingAvailabilitySource returns one record per read and counts reads.
type countingAvailabilitySource struct {
	calls int   // observed reads
	err   error // failure returned instead of candidates
}

// ListModelAvailabilityCandidates records the read and returns a fixed record.
func (s *countingAvailabilitySource) ListModelAvailabilityCandidates(context.Context, *int64, []string, bool) ([]provider.Record, error) {
	s.calls++
	return []provider.Record{{ID: 1}}, s.err
}

// TestCachedAvailabilityProviders repeats reads with equal and different
// filters. Equal filters share one read, callers get independent records, and a
// failure is retried.
func TestCachedAvailabilityProviders(t *testing.T) {
	source := &countingAvailabilitySource{}
	cached := NewCachedAvailabilityProviders(source)
	group, other := int64(1), int64(2)
	read := func(group *int64, platform string) []provider.Record {
		records, err := cached.ListModelAvailabilityCandidates(t.Context(), group, []string{platform}, false)
		require.NoError(t, err)
		return records
	}
	read(&group, capability.PlatformOpenAI)[0].ID = 99
	require.Equal(t, int64(1), read(&group, capability.PlatformOpenAI)[0].ID)
	require.Equal(t, 1, source.calls)
	read(&other, capability.PlatformOpenAI)
	read(&group, capability.PlatformGrok)
	read(nil, capability.PlatformOpenAI)
	require.Equal(t, 4, source.calls)

	failing := &countingAvailabilitySource{err: errors.New("database unavailable")}
	cached = NewCachedAvailabilityProviders(failing)
	for range 2 {
		_, err := cached.ListModelAvailabilityCandidates(t.Context(), &group, nil, false)
		require.ErrorIs(t, err, failing.err)
	}
	require.Equal(t, 2, failing.calls)
}
