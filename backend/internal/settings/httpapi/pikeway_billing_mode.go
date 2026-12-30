package httpapi

// pikeway_billing_mode.go preserves omitted subscription switches and records explicit changes.

func pikewaySubscriptionEnabled(input *bool, previous bool) bool {
	if input == nil {
		return previous
	}
	return *input
}

func pikewayBillingModeAudit(changed []string, before, after bool) []string {
	if before != after {
		return append(changed, "subscription_enabled")
	}
	return changed
}
