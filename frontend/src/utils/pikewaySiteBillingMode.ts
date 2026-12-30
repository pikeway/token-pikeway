// pikewaySiteBillingMode.ts derives public purchase presentation and administrator switch pairs.
import type { RouteLocationNormalizedLoaded } from 'vue-router'

// SiteBillingMode enumerates the three supported administrator choices.
export type SiteBillingMode = 'recharge_and_subscription' | 'recharge_only' | 'subscription_only'

// BillingModeSettings preserves compatibility with older public settings snapshots.
export interface BillingModeSettings {
  subscription_enabled?: boolean // Only explicit false hides subscription presentation.
  payment_balance_disabled?: boolean // Only explicit true disables balance checkout.
}

// SITE_BILLING_MODES defines the administrator selector order.
export const SITE_BILLING_MODES: readonly SiteBillingMode[] = [
  'recharge_and_subscription',
  'recharge_only',
  'subscription_only',
]

// resolveSiteBillingMode maps the unsupported closed pair to recharge-only for editing.
// Purchase availability still checks each switch independently, retaining the empty state.
export function resolveSiteBillingMode(
  settings: BillingModeSettings | null | undefined,
): SiteBillingMode {
  if (settings?.subscription_enabled === false) return 'recharge_only'
  return settings?.payment_balance_disabled === true
    ? 'subscription_only'
    : 'recharge_and_subscription'
}

// billingModeToSettings returns a supported pair, reopening recharge for recharge-only.
export function billingModeToSettings(mode: SiteBillingMode): Required<BillingModeSettings> {
  return {
    subscription_enabled: mode !== 'recharge_only',
    payment_balance_disabled: mode === 'subscription_only',
  }
}

// purchaseTitleKey keeps navigation and page titles aligned with the selected mode.
export function purchaseTitleKey(mode: SiteBillingMode): string {
  if (mode === 'recharge_only') return 'nav.recharge'
  if (mode === 'subscription_only') return 'nav.subscribe'
  return 'nav.buySubscription'
}

// resolveRouteMetaKeys shares mode-dependent purchase copy between page and browser titles.
export function resolveRouteMetaKeys(
  route: Pick<RouteLocationNormalizedLoaded, 'name' | 'meta'>,
  billingMode?: SiteBillingMode,
): { titleKey?: string; descriptionKey?: string } {
  if (route.name === 'PurchaseSubscription' && billingMode) {
    return {
      titleKey: purchaseTitleKey(billingMode),
      descriptionKey:
        billingMode === 'recharge_only'
          ? 'purchase.rechargeDescription'
          : billingMode === 'subscription_only'
            ? 'purchase.subscriptionDescription'
            : 'purchase.description',
    }
  }
  return { titleKey: route.meta.titleKey, descriptionKey: route.meta.descriptionKey }
}

// pikewaySubscriptionRouteDisabled applies only to declared user presentation routes.
export function pikewaySubscriptionRouteDisabled(
  meta: { requiresSubscription?: boolean },
  settings: BillingModeSettings | null | undefined,
): boolean {
  return meta.requiresSubscription === true && settings?.subscription_enabled === false
}

// pikewayBillingNavigation shares purchase labels with the account-menu destinations.
export function pikewayBillingNavigation(
  settings: BillingModeSettings | null | undefined,
  paymentEnabled: boolean,
  t: (key: string) => string,
) {
  return [
    ...(paymentEnabled
      ? [
          {
            path: '/purchase',
            label: t(purchaseTitleKey(resolveSiteBillingMode(settings))),
            icon: 'recharge' as const,
          },
        ]
      : []),
    ...(settings?.subscription_enabled !== false
      ? [{ path: '/subscriptions', label: t('nav.mySubscriptions'), icon: 'creditCard' as const }]
      : []),
  ]
}
