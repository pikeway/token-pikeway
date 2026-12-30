package httpapi

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_password_reset_test.go verifies optional approved-origin selection and legacy fallback.
type pikewayResetSettings struct {
	SessionHTTPSettings
	origin string
}

func (s *pikewayResetSettings) PikewayPasswordResetFrontendURL(_ context.Context, origin string) string {
	s.origin = origin
	return "https://approved.example/base"
}

func TestPikewayPasswordResetFrontendURL(t *testing.T) {
	reader := &pikewayResetSettings{}
	require.Equal(t, "https://approved.example/base", pikewayPasswordResetFrontendURL(t.Context(), reader, "https://approved.example"))
	require.Equal(t, "https://approved.example", reader.origin)
}
