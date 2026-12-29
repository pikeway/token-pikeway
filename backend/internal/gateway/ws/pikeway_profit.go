package ws

import (
	"context"
	"errors"

	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
)

// pikeway_profit.go is a Pikeway addition.

// pikewayTurnQuota rechecks the retained provider before a later turn is sent.
func pikewayTurnQuota(ctx context.Context, platform string) *ClientCloseError {
	if requeststate.PlatformQuotaAllows(ctx, platform) {
		return nil
	}
	err := requeststate.ProfitSelectionError(ctx, errors.New("platform spending limit reached"))
	refusal, _ := requeststate.RefusalFrom(err)
	return NewClientCloseError(1013, refusal.Message, nil)
}

// pikewayNoProviderReason tells a client that its group's price limit or its user's
// platform quota, and not missing capacity, left no provider.
func pikewayNoProviderReason(err error) string {
	if refusal, refused := requeststate.RefusalFrom(err); refused {
		return refusal.Message
	}
	return "no available provider"
}
