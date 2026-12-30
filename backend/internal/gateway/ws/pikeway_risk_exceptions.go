package ws

import "context"

// pikeway_risk_exceptions.go checks the optional local exception policy at the
// connection gate. The upstream refusal and completion marker stay authoritative.

type pikewayRiskPolicy interface {
	PikewayRiskException(context.Context) bool
}

func pikewaySessionBlocked(ctx context.Context, ports EntryPorts, blocked bool) bool {
	if !blocked {
		return false
	}
	policy, ok := ports.(pikewayRiskPolicy)
	return !ok || !policy.PikewayRiskException(ctx)
}
