package payment

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestPreparePaymentConfigKeepsRechargeMultiplierPrecision saves recharge
// rates with up to six decimals unchanged and rejects longer values instead of
// rounding them to a different credited amount.
func TestPreparePaymentConfigKeepsRechargeMultiplierPrecision(t *testing.T) {
	for input, want := range map[float64]string{0.140845: "0.140845", 1: "1.00", 1.5: "1.50", 10: "10.00", 0.000001: "0.000001"} {
		got, err := PreparePaymentConfigWithCurrent(UpdatePaymentConfigRequest{BalanceRechargeMultiplier: &input}, nil)
		require.NoError(t, err)
		require.Equal(t, want, got[SettingBalanceRechargeMult])
	}
	for _, input := range []float64{0.1408451, 0.0000001} {
		_, err := PreparePaymentConfigWithCurrent(UpdatePaymentConfigRequest{BalanceRechargeMultiplier: &input}, nil)
		require.ErrorContains(t, err, "at most 6 decimal places")
	}
}
