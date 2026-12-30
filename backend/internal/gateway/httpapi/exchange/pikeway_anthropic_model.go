package exchange

import "strings"

// pikeway_anthropic_model.go keeps Responses-to-Messages billing fallback aligned
// with the normalized outbound model while retaining original client model metadata.

func pikewayAnthropicFallbackModel(model string) string {
	return strings.TrimSpace(model)
}

func pikewayAnthropicBillingModel(adapter *openAIMessagesExecutionAdapter, model, fallback string) string {
	billing := strings.TrimSpace(adapter.BillingModel(model, fallback))
	if billing == "" {
		billing = strings.TrimSpace(fallback)
	}
	if billing == "" {
		billing = strings.TrimSpace(model)
	}
	return billing
}

func (p *openAINativeAnthropicAdapter) BillingModel(model, fallback string) string {
	return pikewayAnthropicBillingModel(p.openAIMessagesExecutionAdapter, model, fallback)
}
