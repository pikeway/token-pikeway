package provider

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_model_cooldown_diagnostics_test.go checks bounded classification and
// ensures arbitrary stored messages never become diagnostic labels.
func TestPikewayModelCooldownReason(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{ModelNotFoundReason, ModelNotFoundReason},
		{OpenAIImageRateLimitReason + ": private upstream body", OpenAIImageRateLimitReason},
		{CodexPlanGatedModelReason, CodexPlanGatedModelReason},
		{`{"source":"provider_scheduling_threshold","error_message":"private"}`, ProviderSchedulingThresholdReasonSource},
		{`{"scope":"model","status_code":429,"error_message":"private"}`, "temp_unschedulable"},
		{`{"scope":"provider","status_code":429}`, "other"},
		{`{"source":"unrecognized","error_message":"private"}`, "other"},
		{`{invalid`, "other"},
		{"private upstream diagnostic", "other"},
		{"", "other"},
	} {
		record := &Record{Extra: map[string]any{"model_rate_limits": map[string]any{"model": map[string]any{"reason": tc.raw}}}}
		require.Equal(t, tc.want, record.PikewayModelCooldownReason("model"))
		require.Equal(t, tc.raw, record.modelRateLimitReason("model"))
	}
	var missing *Record
	require.Equal(t, "other", missing.PikewayModelCooldownReason("model"))
}
