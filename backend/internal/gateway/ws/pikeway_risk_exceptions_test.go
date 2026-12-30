package ws

import (
	"context"
	"testing"
)

// pikeway_risk_exceptions_test.go checks current local policy against a retained
// connection block without clearing the upstream refusal marker.

type pikewayRiskEntry struct {
	EntryPorts
	exempt bool
}

func (p *pikewayRiskEntry) PikewayRiskException(context.Context) bool { return p.exempt }

func TestPikewaySessionBlockPolicyChanges(t *testing.T) {
	ports := &pikewayRiskEntry{}
	if !pikewaySessionBlocked(t.Context(), ports, true) {
		t.Fatal("empty exception policy must retain the connection block")
	}
	ports.exempt = true
	newConnectionBlock := pikewaySessionBlocked(t.Context(), ports, true)
	if newConnectionBlock {
		t.Fatal("exception evidence must not create a connection block")
	}
	ports.exempt = false
	if pikewaySessionBlocked(t.Context(), ports, newConnectionBlock) {
		t.Fatal("exception evidence became a block after removal")
	}
	ports.exempt = true
	if pikewaySessionBlocked(t.Context(), ports, true) {
		t.Fatal("local exception did not apply to a later turn")
	}
	ports.exempt = false
	if !pikewaySessionBlocked(t.Context(), ports, true) {
		t.Fatal("removing the exception must restore the retained connection block")
	}
	if pikewaySessionBlocked(t.Context(), nil, false) {
		t.Fatal("unblocked connection became blocked")
	}
}
