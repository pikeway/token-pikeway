// pikewaySiteBillingMode.ts reconciles editable checkout tabs while retaining existing payments.
import { computed, watch, type Ref } from 'vue'
import { useAppStore } from '@/stores/app'
import type { CheckoutInfoResponse, SubscriptionPlan } from '@/api/payment.types'

// usePikewayPurchaseMode derives choices from independent public and checkout switches.
export function usePikewayPurchaseMode(input: {
  checkout: Ref<CheckoutInfoResponse> // Current checkout snapshot.
  activeTab: Ref<'recharge' | 'subscription'> // Selected purchase surface.
  selectedPlan: Ref<SubscriptionPlan | null> // Editable subscription choice.
  paymentPhase: Ref<string> // Recovery and in-progress payment ownership.
  showRenewalModal: Ref<boolean> // Current renewal prompt.
  closeDuplicatePlanDialog: () => void // Cancels a displaced duplicate prompt.
  t: (key: string) => string // Reactive interface translator.
}) {
  const appStore = useAppStore()
  const subscriptionAvailable = computed(
    () => appStore.cachedPublicSettings?.subscription_enabled !== false,
  )
  const tabs = computed(() => {
    const result: Array<{ key: 'recharge' | 'subscription'; label: string }> = []
    if (!(
      appStore.cachedPublicSettings?.payment_balance_disabled ??
      input.checkout.value.balance_disabled
    ))
      result.push({ key: 'recharge', label: input.t('payment.tabTopUp') })
    if (subscriptionAvailable.value)
      result.push({ key: 'subscription', label: input.t('payment.tabSubscribe') })
    return result
  })
  watch(
    [tabs, input.selectedPlan, input.paymentPhase],
    ([available]) => {
      if (input.paymentPhase.value !== 'select') return
      if (!available.some((tab) => tab.key === input.activeTab.value)) {
        input.activeTab.value = available[0]?.key ?? 'recharge'
        input.selectedPlan.value = null
        input.showRenewalModal.value = false
        input.closeDuplicatePlanDialog()
      }
    },
    { immediate: true },
  )
  return { tabs, subscriptionAvailable }
}
