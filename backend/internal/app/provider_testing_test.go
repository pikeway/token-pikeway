package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry/logging"
	"github.com/TokenFlux/TokenRouter/internal/provider"
)

// TestLogProviderTestFailureAttributesAndRedacts logs a long upstream error that
// quotes a credential across the length limit.
func TestLogProviderTestFailureAttributesAndRedacts(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	message := strings.Repeat("x", 2030) + ` {"api_key":"secret-credential-value"}`
	logProviderTestFailure(logging.IntoContext(t.Context(), zap.New(core)), provider.TestFailure{
		ProviderID: 7, Platform: "anthropic", Type: "oauth", Model: "claude", Err: errors.New(message),
	})
	require.Equal(t, 1, logs.Len())
	fields := logs.All()[0].ContextMap()
	require.EqualValues(t, 7, fields["provider_id"])
	require.Equal(t, "anthropic", fields["platform"])
	require.Equal(t, "claude", fields["model"])
	require.NotContains(t, fields["error"], "secret")
	require.LessOrEqual(t, len(fields["error"].(string)), 2048)
}
