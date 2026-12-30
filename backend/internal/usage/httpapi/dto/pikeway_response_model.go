package dto

import (
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/usage"
)

// pikeway_response_model.go projects final model identity under the recorded
// group's current disclosure policy, keeping the intermediate model chain private.

// pikewayApplyResponseModel requires an active opt-in from the matching group.
// Historical rows prefer the upstream declaration, then outbound and internal
// model names. Identical client-facing names omit the optional field.
// @project-doc docs/domains/routing_and_billing.md#usage_response_model
func (u *UsageLog) pikewayApplyResponseModel(l *usage.UsageLog) {
	if l.Group != nil && l.GroupID != nil && l.Group.ID == *l.GroupID &&
		l.Group.RoutingPolicy.Enabled && l.Group.RoutingPolicy.FeaturesConfig.ResponseModelExposed() {
		for _, candidate := range []*string{l.UpstreamResponseModel, l.UpstreamModel, &l.Model} {
			if candidate == nil || strings.TrimSpace(*candidate) == "" {
				continue
			}
			final := strings.TrimSpace(*candidate)
			if final != u.Model {
				u.ResponseModel = &final
			}
			break
		}
	}
}
