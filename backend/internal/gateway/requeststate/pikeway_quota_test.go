package requeststate

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlatformQuotaStaysFixedWithinATurn(t *testing.T) {
	blocked := map[string]string{"openai": "weekly"}
	reads := 0
	ctx := WithPlatformQuota(t.Context(), func(context.Context) map[string]string { reads++; return blocked })
	cause := errors.New("nothing free")
	require.True(t, PlatformQuotaAllows(ctx, "anthropic"))
	require.Equal(t, cause, ProfitSelectionError(ctx, cause), "the limit refused nobody")

	require.False(t, PlatformQuotaAllows(ctx, "openai"))
	_, reported := RequestRefusal(ctx)
	require.False(t, reported, "another platform may still serve")
	err := ProfitSelectionError(ctx, cause)
	require.ErrorIs(t, err, cause)
	require.Equal(t, err, ProfitSelectionError(ctx, err))
	refusal, ok := RefusalFrom(err)
	require.True(t, ok && refusal.Quota)
	require.Contains(t, refusal.Message, "weekly spending limit for openai")

	blocked = nil
	require.False(t, PlatformQuotaAllows(ctx, "openai"))
	require.Equal(t, 1, reads)
	RestartPlatformQuota(ctx)
	require.True(t, PlatformQuotaAllows(ctx, "openai"))
	_, reported = RequestRefusal(ctx)
	require.False(t, reported)
}
