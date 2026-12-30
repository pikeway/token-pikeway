package requeststate

import "context"

// pikeway_compatibility.go snapshots startup compatibility choices on each gateway request.

type pikewayCompatibilityKey struct{}

// PikewayCompatibility contains gateway configuration values, independent of protocol codecs.
type PikewayCompatibility struct {
	MinResponsesOutputTokens             int64
	AlphaSearchMaxConcurrentPerUser      int
	AlphaSearchWaitTimeoutSeconds        int
	AntigravityGeminiOmitIncludeThoughts bool
}

// WithPikewayCompatibility installs values that remain fixed across request retries and WS turns.
func WithPikewayCompatibility(ctx context.Context, value PikewayCompatibility) context.Context {
	return context.WithValue(ctx, pikewayCompatibilityKey{}, value)
}

// PikewayCompatibilityFromContext distinguishes absent configuration from an explicit zero floor.
func PikewayCompatibilityFromContext(ctx context.Context) (PikewayCompatibility, bool) {
	if ctx == nil {
		return PikewayCompatibility{}, false
	}
	value, ok := ctx.Value(pikewayCompatibilityKey{}).(PikewayCompatibility)
	return value, ok
}
