package requeststate

import "context"

// session_family.go carries the affinity keys that link a session to the
// conversations that spawned it.

type sessionFamilyKey struct{}

// SessionFamily holds tenant-scoped affinity keys, never raw identifiers.
type SessionFamily struct {
	Own       []string // names children may use for this session
	Ancestors []string // parent, then root
}

// WithSessionFamily returns ctx carrying family, or ctx itself when it is empty.
func WithSessionFamily(ctx context.Context, family SessionFamily) context.Context {
	if len(family.Own) == 0 && len(family.Ancestors) == 0 {
		return ctx
	}
	return context.WithValue(ctx, sessionFamilyKey{}, family)
}

// SessionFamilyFromContext returns the family of the request, empty if it has none.
func SessionFamilyFromContext(ctx context.Context) SessionFamily {
	family, _ := ctx.Value(sessionFamilyKey{}).(SessionFamily)
	return family
}
