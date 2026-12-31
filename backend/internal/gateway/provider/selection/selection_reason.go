package selection

import (
	"context"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	schedulercore "github.com/TokenFlux/TokenRouter/internal/scheduler"
)

// selection_reason.go explains a finished selection in terms of the session that
// asked for it. The scheduling layer alone cannot: weighted affinity and the
// pool of a basic group both report load balancing for a sticky choice.

// sessionSelectionReason compares the chosen provider with the binding the
// session had before selection, which candidate policy keeps in ctx. A pinned
// retry repeats an earlier choice and gives no reason of its own.
func sessionSelectionReason(ctx context.Context, sessionHash string, decision schedulercore.PlatformDecision, providerID int64, excluded map[int64]struct{}) string {
	if schedulercore.RetryProvider(ctx) != 0 {
		return ""
	}
	state, _ := ctx.Value(candidatePolicyKey{}).(candidatePolicy)
	switch {
	case decision.StickyPreviousHit || decision.Layer == schedulercore.OpenAIProviderScheduleLayerPreviousResponse:
		return gatewayprovider.SelectedByPreviousResponse
	case decision.Layer == schedulercore.OpenAIProviderScheduleLayerGuardianParent:
		return gatewayprovider.SelectedByGuardianParent
	case decision.Layer == schedulercore.OpenAIProviderScheduleLayerParentSession:
		return gatewayprovider.SelectedByParent
	case state.stickyID > 0 && state.stickyID == providerID:
		return gatewayprovider.SelectedBySticky
	case len(excluded) > 0:
		return gatewayprovider.SelectedByFailover
	case state.stickyID > 0:
		return gatewayprovider.SelectedByRebinding
	case sessionHash == "":
		return gatewayprovider.SelectedWithoutSession
	default:
		return gatewayprovider.SelectedForNewSession
	}
}
