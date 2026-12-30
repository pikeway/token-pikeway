import { describe, expect, it } from 'vitest'
import { quoteRechargeOffer, validRechargeOfferTiers } from '../pikewayRechargeOffer'

// pikewayRechargeOffer.spec.ts compares campaign previews with backend decimal and tier fixtures.
describe('recharge offers', () => {
  it.each([
    ['bonus', 'CNY', 100, 1.5, 20, 100, 180, 30],
    ['discount', 'CNY', 100, 1.5, 20, 80, 150, 30],
    ['bonus', 'CNY', 1, 1.25, 10, 1, 1.38, 0.13],
    ['discount', 'KWD', 1.005, 2, 10, 0.905, 2.01, 0.2],
    ['discount', 'JPY', 105, 1, 10, 95, 105, 10],
    ['discount', 'CNY', 0.01, 1, 99.99, 0, 0.01, 0.01],
  ] as const)(
    'quotes %s in %s at %s',
    (mode, currency, amount, rate, percent, payBase, credited, bonus) => {
      expect(
        quoteRechargeOffer(
          amount,
          rate,
          [{ min_amount: 0, bonus_percent: percent }],
          mode,
          currency,
        ),
      ).toEqual({ payBase, credited, bonus, percent })
    },
  )
  it('uses the highest qualifying original threshold and leaves defaults unchanged', () => {
    const tiers = [
      { min_amount: 100, bonus_percent: 20 },
      { min_amount: 10, bonus_percent: 5 },
    ]
    expect(quoteRechargeOffer(99.99, 1, tiers).percent).toBe(5)
    expect(quoteRechargeOffer(100, 1, tiers).percent).toBe(20)
    expect(quoteRechargeOffer(9.99, 1, tiers).percent).toBe(0)
    expect(quoteRechargeOffer(100, 1).credited).toBe(100)
  })
  it('rejects duplicate thresholds and free-payment discounts', () => {
    expect(validRechargeOfferTiers([{ min_amount: 0, bonus_percent: 100 }], 'discount')).toBe(false)
    expect(
      validRechargeOfferTiers(
        [
          { min_amount: 0, bonus_percent: 10 },
          { min_amount: 0, bonus_percent: 20 },
        ],
        'bonus',
      ),
    ).toBe(false)
  })
})
