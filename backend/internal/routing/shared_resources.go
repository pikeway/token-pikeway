package routing

import (
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/pkg/apperror"
	"github.com/TokenFlux/TokenRouter/internal/routing/accessview"
)

// shared_resources.go rejects malformed lists of shared upstream resources when
// a group is saved, so that no entry is silently without effect.

const (
	maxSharedResources      = 1000
	maxSharedResourceLength = 512
)

// validateSharedResources requires a bounded list of plain identifiers.
func validateSharedResources(policy accessview.GroupRoutingPolicy) error {
	value, found := policy.FeaturesConfig["shared_upstream_resources"]
	if !found {
		return nil
	}
	invalid := apperror.BadRequest("INVALID_ROUTING_POLICY", "shared_upstream_resources must be a list of up to 1000 resource IDs, or \"*\"")
	listed, count := policy.FeaturesConfig.SharedUpstreamResources(), 0
	switch value := value.(type) {
	case []any:
		count = len(value)
	case []string:
		count = len(value)
	default:
		return invalid
	}
	if len(listed) != count || count > maxSharedResources {
		return invalid
	}
	for _, id := range listed {
		if id == "" || id != strings.TrimSpace(id) || len(id) > maxSharedResourceLength {
			return invalid
		}
		if id != "*" && strings.Contains(id, "*") {
			return apperror.BadRequest("INVALID_ROUTING_POLICY", "shared_upstream_resources accepts \"*\" only as a whole entry")
		}
	}
	return nil
}
