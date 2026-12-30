package httpapi

import "context"

// pikeway_password_reset.go allows a site-owned reader to choose an approved
// reset link base without widening the session settings contract for fixtures.

func pikewayPasswordResetFrontendURL(ctx context.Context, settings SessionHTTPSettings, origin string) string {
	if reader, ok := settings.(interface {
		PikewayPasswordResetFrontendURL(context.Context, string) string
	}); ok {
		return reader.PikewayPasswordResetFrontendURL(ctx, origin)
	}
	return settings.GetFrontendURL(ctx)
}
