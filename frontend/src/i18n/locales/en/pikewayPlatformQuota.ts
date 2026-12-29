// pikewayPlatformQuota.ts is a Pikeway addition: texts of a user's platform limits.
export default {
  platformQuota: {
    title: 'Spending limits per platform',
    hint: 'The most this user may spend on each platform, in USD. Empty means no limit, 0 blocks the platform.',
    help: "Counted per calendar day, week (from Monday) and month in the server's time zone. Balance and subscription spending count, and a team's spending counts for its payer. When one platform is used up, the group's other platforms still work; if none is left, requests get 429. Charges are recorded when a request ends, so a limit can be slightly exceeded.",
    daily: 'Daily',
    weekly: 'Weekly',
    monthly: 'Monthly',
    used: '${amount} used',
    loadFailed: 'The current limits could not be loaded. Reopen the form before changing them.',
    saveFailed: 'The user was saved, but the platform limits were not: {error}',
  },
}
