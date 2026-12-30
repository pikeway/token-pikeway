package httpapi

import (
	"time"

	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
)

// pikeway_alpha_admission.go applies the request-scoped search queue configuration.

func (p *request) pikewayAcquireSearch() func() {
	limit, timeout := 3, 15*time.Second
	if policy, ok := requeststate.PikewayCompatibilityFromContext(p.c.Request.Context()); ok {
		limit = policy.AlphaSearchMaxConcurrentPerUser
		timeout = time.Duration(policy.AlphaSearchWaitTimeoutSeconds) * time.Second
	}
	return p.h.pikewaySearch.acquire(p.c.Request.Context(), p.userID, limit, timeout)
}
