// pikewaySiteBillingMode.ts owns site-mode selectors and shell subscription observation.
import { computed, onBeforeUnmount, watch, type Ref } from 'vue'
import type { PublicSettings } from '@/api/settings.types'
import { resolveSiteBillingMode } from '@/utils/pikewaySiteBillingMode'

// BillingSettingsSource exposes only the public snapshot consumed by presentation.
interface BillingSettingsSource {
  cachedPublicSettings: PublicSettings | null // Last accepted public snapshot.
}

// SubscriptionObserver keeps lifecycle hooks independent from the store implementation.
interface SubscriptionObserver {
  fetchActiveSubscriptions: (force?: boolean) => Promise<unknown> // Shared refresh action.
  startPolling: () => void // Begins periodic observation.
  stopPolling: () => void // Ends periodic observation.
}

// usePikewayBillingSettings keeps older snapshots in the combined mode.
export function usePikewayBillingSettings(settings: Ref<PublicSettings | null>) {
  return {
    subscriptionEnabled: computed(() => settings.value?.subscription_enabled !== false),
    siteBillingMode: computed(() => resolveSiteBillingMode(settings.value)),
  }
}

// pikewaySubscriptionRefresh omits presentation reads when subscriptions are hidden.
export function pikewaySubscriptionRefresh(
  appStore: BillingSettingsSource,
  subscriptionStore: Pick<SubscriptionObserver, 'fetchActiveSubscriptions'>,
): Promise<unknown>[] {
  return appStore.cachedPublicSettings?.subscription_enabled !== false
    ? [subscriptionStore.fetchActiveSubscriptions(true)]
    : []
}

// usePikewaySubscriptionPolling follows session and visibility switches without changing rights.
export function usePikewaySubscriptionPolling(
  authStore: { isAuthenticated: boolean; user?: { id: number } | null },
  appStore: BillingSettingsSource,
  subscriptionStore: SubscriptionObserver,
) {
  watch(
    [
      () => (authStore.isAuthenticated ? (authStore.user?.id ?? 'authenticated') : null),
      () => appStore.cachedPublicSettings?.subscription_enabled !== false,
    ],
    ([session, enabled]) => {
      subscriptionStore.stopPolling()
      if (!session || !enabled) return
      subscriptionStore.fetchActiveSubscriptions().catch((error) => {
        console.error('Failed to preload subscriptions:', error)
      })
      subscriptionStore.startPolling()
    },
    { immediate: true },
  )

  onBeforeUnmount(() => subscriptionStore.stopPolling())
}
