package admission

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRefineSelectionFailureCooldownReasons supplies scheduler diagnostics with
// different cooldown reasons. It checks only effective rate limits change the
// temporary diagnosis, and text in a client model name is ignored.
func TestRefineSelectionFailureCooldownReasons(t *testing.T) {
	for _, tc := range []struct {
		name    string // cooldown evidence
		message string // scheduler error text
		limited bool   // expected rate-limit diagnosis
	}{
		{"no breakdown", "no providers supporting model: m (total=2 model_rate_limited=2)", true},
		{"missing model only", "no providers supporting model: m (total=2 model_rate_limited=2 model_rate_limited_reasons=upstream_404_model_not_found:2)", false},
		{"other reasons only", "no providers (model_rate_limited=3 model_rate_limited_reasons=openai_image_capability_lost:1,temp_unschedulable:1,upstream_400_codex_plan_gated_model:1)", false},
		{"mixed", "no providers (model_rate_limited=2 client_restricted=1 model_rate_limited_reasons=other:1,upstream_404_model_not_found:1)", true},
		{"provider limit", "no providers (rate_limited=1 model_rate_limited=1 model_rate_limited_reasons=temp_unschedulable:1)", true},
		{"appended total", "no providers (model_rate_limited=5 model_rate_limited=1 model_rate_limited_reasons=temp_unschedulable:1)", false},
		{"model name", "no providers supporting model: rate_limited=9", false},
		{"model name with details", "no providers supporting model: rate_limited=9 (total=1 model_rate_limited=0)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fallback := SelectionProblem{Kind: SelectionUnavailable, Message: "Service temporarily unavailable"}
			got := RefineSelectionFailure(errors.New(tc.message), fallback)
			if tc.limited {
				require.Equal(t, SelectionRateLimited, got.Kind)
				return
			}
			require.Equal(t, fallback, got)
		})
	}
}
