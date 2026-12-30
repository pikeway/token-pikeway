package billing

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_subscription_bulk_test.go validates confirmed batch bounds before
// any per-item entitlement transaction can execute.

func TestPikewaySubscriptionBulkValidation(t *testing.T) {
	for _, action := range []string{"extend", "reset_quota", "revoke", "restore"} {
		input := &PikewaySubscriptionBulkInput{SubscriptionIDs: []int64{1, 1, 2}, Action: action, Days: -1, Daily: true, Confirm: true}
		require.NoError(t, input.Validate())
		input.Confirm = false
		require.Error(t, input.Validate())
	}
	for _, input := range []*PikewaySubscriptionBulkInput{
		nil,
		{Action: "extend", Days: 1, Confirm: true},
		{SubscriptionIDs: []int64{0}, Action: "revoke", Confirm: true},
		{SubscriptionIDs: []int64{1}, Action: "extend", Days: 0, Confirm: true},
		{SubscriptionIDs: []int64{1}, Action: "extend", Days: 36501, Confirm: true},
		{SubscriptionIDs: []int64{1}, Action: "reset_quota", Confirm: true},
		{SubscriptionIDs: []int64{1}, Action: "unknown", Confirm: true},
	} {
		require.Error(t, input.Validate())
	}
}
