package anthropic

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestIsThinkingBudgetConstraintErrorKnowsBasetenReserve requires the budget
// repair for Baseten's wording of the 1024 token minimum, while other errors
// about reasoning tokens stay unrepaired.
func TestIsThinkingBudgetConstraintErrorKnowsBasetenReserve(t *testing.T) {
	require.True(t, IsThinkingBudgetConstraintError("Baseten reasoning is enabled: max_tokens must be greater than 1024 to reserve tokens for a final answer"))
	require.False(t, IsThinkingBudgetConstraintError("max_tokens must be greater than 1024 to reserve tokens for a final answer"))
	require.False(t, IsThinkingBudgetConstraintError("Baseten reasoning is enabled but the quota of 1024 tokens is used up"))
}
