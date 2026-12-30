// pikewaySiteBillingMode.ts provides administrator site-mode copy.
export default {
  siteBillingMode: {
    title: 'Site Billing Mode',
    description:
      'Controls which purchase options users see. Defaults to "Recharge & Subscription".',
    label: 'Purchase options',
    options: {
      recharge_and_subscription: 'Recharge & Subscription',
      recharge_only: 'Recharge only',
      subscription_only: 'Subscription only',
    },
    hints: {
      recharge_and_subscription: 'Users can both top up their balance and buy subscription plans.',
      recharge_only:
        'Hides "My Subscriptions", the purchase-page subscription tab, the header subscription badge and the usage billing-type filter; direct visits to "My Subscriptions" return to the dashboard. The admin sidebar also hides the "Subscription Management" entry (the page stays reachable by URL). Existing subscription billing and redeem-code subscriptions are unaffected.',
      subscription_only:
        'The purchase page only offers subscription plans and the sidebar entry reads "Subscription"; balance top-up orders are rejected. Redeem codes, affiliate payouts and other balance credits are unaffected.',
    },
  },
}
