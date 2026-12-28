package ws

import "github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"

// pikeway_profit.go is a Pikeway addition.

// pikewayNoProviderReason tells a client that its group's price limit, and not
// missing capacity, left no provider.
func pikewayNoProviderReason(err error) string {
	if requeststate.IsProfitLimit(err) {
		return requeststate.ProfitLimitMessage
	}
	return "no available provider"
}
