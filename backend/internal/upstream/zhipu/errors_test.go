package zhipu

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestStatedQuotaReset reads the Beijing-time reset from a quota message and
// ignores times that are past or implausibly far ahead.
func TestStatedQuotaReset(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	const message = "已达到 5 小时的使用上限。您的限额将在 2026-08-14 22:30:00 重置。"

	reset := StatedQuotaReset(message, now)
	require.NotNil(t, reset)
	require.True(t, reset.Equal(time.Date(2026, 8, 14, 14, 30, 0, 0, time.UTC)))

	require.Nil(t, StatedQuotaReset(message, now.Add(3*time.Hour)))
	require.Nil(t, StatedQuotaReset(message, now.Add(-60*24*time.Hour)))
	require.Nil(t, StatedQuotaReset("Too many requests", now))
}
