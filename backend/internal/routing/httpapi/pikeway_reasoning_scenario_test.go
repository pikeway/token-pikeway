package httpapi

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_reasoning_scenario_test.go checks pricing_handler.go request and response mappers.

// TestReasoningEffortPricingDTO preserves generic and legacy inputs through both mappers.
func TestReasoningEffortPricingDTO(t *testing.T) {
	cards := pricingRequestToService([]modelPricingRequest{{Models: []string{"model"}, ReasoningEffortMultipliers: map[string]float64{"high": 2, "max": 1}, MaxReasoningEffortMultiplier: new(3.0)}})
	require.Equal(t, map[string]float64{"high": 2, "max": 1}, cards[0].ReasoningEffortMultipliers)
	response := pricingToResponse(&cards[0])
	require.Equal(t, cards[0].ReasoningEffortMultipliers, response.ReasoningEffortMultipliers)
	require.Equal(t, 3.0, *response.MaxReasoningEffortMultiplier)
}
