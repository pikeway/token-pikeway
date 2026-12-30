import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, shallowMount } from '@vue/test-utils'
import PaymentView from '../PaymentView.vue'
import en from '@/i18n/locales/en'
import type { CheckoutInfoResponse } from '@/api/payment.types'

// PikewayRechargeOffer.spec.ts verifies mounted checkout campaign fees, limits and personal-rate composition.
enableAutoUnmount(afterEach)
const load = vi.hoisted(() => vi.fn())
vi.mock('@/api/payment', () => ({ paymentAPI: { getCheckoutInfo: load } }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/purchase', query: {} }),
  useRouter: () => ({ replace: vi.fn(), push: vi.fn(), resolve: vi.fn() }),
}))
vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    user: { balance: 0, email: 'buyer@example.invalid' },
    refreshUser: vi.fn(),
  }),
}))
vi.mock('@/stores/payment', () => ({ usePaymentStore: () => ({ createOrder: vi.fn() }) }))
vi.mock('@/stores/subscriptions', () => ({
  useSubscriptionStore: () => ({
    activeSubscriptions: [],
    fetchActiveSubscriptions: vi.fn().mockResolvedValue([]),
  }),
}))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    cachedPublicSettings: { subscription_enabled: true },
    showError: vi.fn(),
    showInfo: vi.fn(),
    showWarning: vi.fn(),
  }),
}))

describe('Pikeway recharge checkout', () => {
  it.each(['bonus', 'discount'])('composes %s with personal terms before fees', async (mode) => {
    load.mockResolvedValue({
      data: {
        methods: {
          wxpay: {
            currency: 'CNY',
            daily_limit: 0,
            daily_used: 0,
            daily_remaining: 0,
            single_min: 0,
            single_max: mode === 'discount' ? 90 : 200,
            fee_fixed: 1,
            fee_rate: 2,
            available: true,
          },
        },
        global_min: 0,
        global_max: 0,
        min_amount: 1,
        max_amount: 1000,
        base_currency: 'CNY',
        plans: [],
        balance_disabled: false,
        balance_recharge_multiplier: 1.5,
        default_balance_recharge_multiplier: 2,
        user_balance_recharge_multiplier: 1.5,
        recharge_bonus_tiers: [{ min_amount: 100, bonus_percent: 20 }],
        recharge_bonus_mode: mode,
        recharge_bonus_notice: '<script>bad()</script>Campaign',
        subscription_usd_to_cny_rate: 0,
        recharge_fee_rate: 0,
        method_fees: {},
        help_text: '',
        help_image_url: '',
        stripe_publishable_key: '',
      } satisfies CheckoutInfoResponse,
    })
    const wrapper = shallowMount(PaymentView, {
      global: {
        plugins: [createPinia(), createI18n({ legacy: false, locale: 'en', messages: { en } })],
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          MotionTransition: { template: '<slot />' },
          Teleport: true,
        },
      },
    })
    await flushPromises()
    const view = wrapper.vm as unknown as {
      amount: number // Selected original principal.
      selectedMethod: string // Checkout method.
      creditedAmount: number // Delivered units.
      totalAmount: number // Authoritative preview charge.
      canSubmit: boolean // Current method and range eligibility.
      globalMaxAmount: number // Input bound, preserving discounted qualifying presets.
      renderedOfferNotice: string // Sanitized campaign copy.
    }
    view.amount = 100
    view.selectedMethod = 'wxpay'
    await flushPromises()
    expect(view.creditedAmount).toBe(mode === 'discount' ? 150 : 180)
    expect(view.totalAmount).toBe(mode === 'discount' ? 82.6 : 103)
    expect(view.canSubmit).toBe(true)
    expect(view.renderedOfferNotice).not.toContain('<script>')
    if (mode === 'discount') expect(view.globalMaxAmount).toBe(1000)
  })
})
