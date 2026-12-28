package scheduler

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestStickyHitRatioCountsSelectionOnce keeps the ratio at one when a selection
// matches both affinity IDs.
func TestStickyHitRatioCountsSelectionOnce(t *testing.T) {
	metrics := &PlatformMetrics{}
	metrics.RecordSelect(PlatformDecision{StickyPreviousHit: true, StickySessionHit: true})
	require.InDelta(t, 1, metrics.Snapshot(1).StickyHitRatio, 1e-9)
	metrics.RecordSelect(PlatformDecision{})
	require.InDelta(t, 0.5, metrics.Snapshot(1).StickyHitRatio, 1e-9)
}
