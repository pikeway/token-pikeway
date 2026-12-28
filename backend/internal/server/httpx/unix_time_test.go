package httpx

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestUnixTimeRejectsYearsJSONCannotEncode covers both limits, the values just
// outside them, and integers that would wrap inside time.Unix.
func TestUnixTimeRejectsYearsJSONCannotEncode(t *testing.T) {
	for _, seconds := range []int64{minJSONUnixSeconds, -1, 0, 1_800_000_000, maxJSONUnixSeconds} {
		got, err := UnixTime(seconds)
		require.NoError(t, err)
		for _, offset := range []int{-12 * 3600, 14 * 3600} {
			_, err = json.Marshal(got.In(time.FixedZone("test", offset)))
			require.NoError(t, err)
		}
	}
	for _, seconds := range []int64{math.MinInt64, minJSONUnixSeconds - 1, maxJSONUnixSeconds + 1, 1_800_000_000_000, math.MaxInt64} {
		_, err := UnixTime(seconds)
		require.ErrorIs(t, err, ErrUnixTimeOutOfRange)
	}
}
