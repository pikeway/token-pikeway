package postgres

import (
	entsql "entgo.io/ent/dialect/sql"

	dbpredicate "github.com/TokenFlux/TokenRouter/ent/predicate"
	"github.com/TokenFlux/TokenRouter/internal/provider"
)

// pikeway_user_off.go is a Pikeway addition: the SQL side of
// Record.PikewayUserOff. Providers a customer switched off take no requests.

// pikewayNotUserOffSQL expects the providers table under the alias a.
const pikewayNotUserOffSQL = `COALESCE(a.extra->'` + provider.PikewayUserOffExtraKey + `', 'false'::jsonb) <> 'true'::jsonb`

// pikewayNotUserOff is the Ent form of pikewayNotUserOffSQL.
func pikewayNotUserOff() dbpredicate.Provider {
	return dbpredicate.Provider(func(s *entsql.Selector) {
		s.Where(entsql.ExprP("COALESCE(" + s.C("extra") + "->'" + provider.PikewayUserOffExtraKey + "', 'false'::jsonb) <> 'true'::jsonb"))
	})
}
