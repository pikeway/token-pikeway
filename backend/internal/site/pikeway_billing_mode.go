package site

import "strconv"

// pikeway_billing_mode.go owns the opt-out presentation switch; it never gates granted rights.

const (
	SettingKeySubscriptionEnabled = "subscription_enabled"
)

// @project-doc docs/interfaces/configuration.md#site_billing_mode
func pikewaySubscriptionEnabled(values map[string]string) bool {
	return values[SettingKeySubscriptionEnabled] != "false"
}

func pikewayPrepareBillingMode(values map[string]string, input *AdminSettings) {
	values[SettingKeySubscriptionEnabled] = strconv.FormatBool(input.SubscriptionEnabled)
}
