import { describe, expect, it } from 'vitest'
import { applyMonthlyCredit, readMonthlyCredit } from '../ollamaCredit'

// ollamaCredit.spec.ts checks how the monthly credit draft is stored and restored.

describe('applyMonthlyCredit', () => {
  // Only a credit account keeps the amount. Blank input clears an earlier value, and an
  // invalid amount is reported instead of being dropped silently.
  it.each([
    { platform: 'ollama_cloud', mode: 'payg', input: ' 60.5 ', stored: 60.5, error: false },
    { platform: 'ollama_cloud', mode: 'payg', input: '', stored: undefined, error: false },
    { platform: 'ollama_cloud', mode: 'payg', input: '60abc', stored: undefined, error: true },
    { platform: 'ollama_cloud', mode: 'payg', input: '0', stored: undefined, error: true },
    { platform: 'ollama_cloud', mode: 'coding', input: '60', stored: undefined, error: false },
    { platform: 'kimi', mode: 'payg', input: '60', stored: undefined, error: false },
  ])('$platform $mode "$input"', ({ platform, mode, input, stored, error }) => {
    const credentials: Record<string, unknown> = { monthly_credit_usd: 300 }
    expect(applyMonthlyCredit(platform, mode, input, credentials) !== null).toBe(error)
    expect(credentials.monthly_credit_usd).toBe(stored)
  })
})

describe('readMonthlyCredit', () => {
  // Missing and unusable stored values open as a blank field.
  it('restores only positive amounts', () => {
    expect(readMonthlyCredit({ monthly_credit_usd: 60 })).toBe('60')
    expect(readMonthlyCredit({ monthly_credit_usd: -1 })).toBe('')
    expect(readMonthlyCredit(undefined)).toBe('')
  })
})
