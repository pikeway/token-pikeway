// providerExpiry.ts computes the expiry presets of the provider create and edit forms.

// getProviderExpiryTimestamp returns Unix seconds for the same local day and minute the
// given number of calendar months after now. Days missing from the target month use its
// last day, so January 31 plus one month is the end of February.
export function getProviderExpiryTimestamp(months: number, now = new Date()): number {
  const expiry = new Date(now)
  expiry.setSeconds(0, 0)
  expiry.setDate(1)
  expiry.setMonth(expiry.getMonth() + months)
  const lastDay = new Date(expiry.getFullYear(), expiry.getMonth() + 1, 0).getDate()
  expiry.setDate(Math.min(now.getDate(), lastDay))
  return Math.floor(expiry.getTime() / 1000)
}
