import type { Provider } from '@/api/admin/providers.types'

// ollamaCredit.ts stores the monthly amount of an Ollama Cloud credit account and derives
// how much of it is used. Ollama reports only the remaining balance as page text, so the
// administrator supplies the total. These values are for display and never pause a provider.

const monthlyCreditCredential = 'monthly_credit_usd'

// isOllamaCreditAccount reports whether a platform and mode spend a monthly credit amount.
export function isOllamaCreditAccount(platform: string, mode: unknown): boolean {
  return platform === 'ollama_cloud' && mode === 'payg'
}

// positiveAmount accepts a complete positive decimal and rejects every other value.
function positiveAmount(value: unknown): number | null {
  const amount = typeof value === 'string' && value.trim() === '' ? NaN : Number(value ?? NaN)
  return Number.isFinite(amount) && amount > 0 ? amount : null
}

// readMonthlyCredit returns stored credentials as editable text, or blank when unset.
export function readMonthlyCredit(credentials: Record<string, unknown> | undefined): string {
  return positiveAmount(credentials?.[monthlyCreditCredential])?.toString() ?? ''
}

// applyMonthlyCredit writes the entered amount to credentials. Blank input and other
// account kinds remove it. It returns a translation key when the input is not a positive
// number.
export function applyMonthlyCredit(
  platform: string,
  mode: unknown,
  input: string,
  credentials: Record<string, unknown>,
): string | null {
  delete credentials[monthlyCreditCredential]
  if (!isOllamaCreditAccount(platform, mode) || input.trim() === '') return null
  const amount = positiveAmount(input)
  if (amount === null) return 'admin.providers.ollamaCloud.monthlyCreditInvalid'
  credentials[monthlyCreditCredential] = amount
  return null
}

// ollamaCreditUsage reads the balance text of a credit account and, when both the balance
// and the monthly amount are numeric, the used share from 0 to 100.
export function ollamaCreditUsage(
  provider: Pick<Provider, 'platform' | 'credentials'>,
  balance: string | undefined,
): { balance: string; total: number | null; usedPercent: number | null } | null {
  if (!balance || !isOllamaCreditAccount(provider.platform, provider.credentials?.provider_mode)) {
    return null
  }
  const total = positiveAmount(provider.credentials?.[monthlyCreditCredential])
  const digits = balance.replace(/USD|[$,\s]/gi, '')
  if (total === null || !/^-?\d+(\.\d+)?$/.test(digits))
    return { balance, total, usedPercent: null }
  const used = ((total - Number(digits)) / total) * 100
  return { balance, total, usedPercent: Math.min(Math.max(used, 0), 100) }
}
