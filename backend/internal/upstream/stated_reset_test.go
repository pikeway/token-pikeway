package upstream

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestStatedResetAfter covers the marker, combined parts, and unusable text.
func TestStatedResetAfter(t *testing.T) {
	for message, want := range map[string]time.Duration{
		"You've reached your 5-hour usage limit. Resets in 2h 41m (3:00 PM)": 2*time.Hour + 41*time.Minute,
		"It resets  in 3 days.":                3 * 24 * time.Hour,
		"resets in 1 week":                     7 * 24 * time.Hour,
		"resets in 0h":                         0,
		"resets in 999999999999999999999 days": 0,
		"resets soon":                          0,
		"resets in a while":                    0,
	} {
		require.Equal(t, want, StatedResetAfter(message, "resets in"), message)
	}
	require.Equal(t, 3*time.Hour+20*time.Minute, StatedResetAfter("Try again in 3h 20m.", "try again in"))
}
