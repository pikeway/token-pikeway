package promotion

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_affiliate_withdraw_test.go checks precision boundaries and required
// retry identity before any affiliate persistence can execute.

func TestPikewayWithdrawalAmountPrecision(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"1.000000015", "1.00000002"},
		{"0.000000005", "0.00000001"},
		{"999999999999.99999999", "999999999999.99999999"},
		{"0001.20", "1.20000000"},
	} {
		got, err := PikewayNormalizeWithdrawalAmount(tc.raw)
		require.NoError(t, err, tc.raw)
		require.Equal(t, tc.want, got)
	}
	for _, raw := range []string{"", "0", "-1", "0.000000004", "NaN", "1e3", "1000000000000", "999999999999.999999995", "1..2"} {
		_, err := PikewayNormalizeWithdrawalAmount(raw)
		require.Error(t, err, raw)
	}
}

func TestPikewayWithdrawalIdentity(t *testing.T) {
	first, err := PikewayWithdrawalIdentity(1, "same-key")
	require.NoError(t, err)
	again, err := PikewayWithdrawalIdentity(1, "same-key")
	require.NoError(t, err)
	require.Equal(t, first, again)
	other, err := PikewayWithdrawalIdentity(2, "same-key")
	require.NoError(t, err)
	require.NotEqual(t, first, other)
	for _, key := range []string{"", " ", "bad key", "bad\nkey"} {
		_, err := PikewayWithdrawalIdentity(1, key)
		require.Error(t, err)
	}
}
