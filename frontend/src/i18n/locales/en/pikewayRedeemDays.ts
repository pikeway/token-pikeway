// pikewayRedeemDays.ts is a Pikeway addition: texts of redeem codes with their own day count.
export default {
  redeemDays: {
    label: 'Days',
    placeholder: "Empty uses the plan's duration",
    hint: "A negative number shortens the user's running subscription of this plan, for example -7 takes 7 days off. The subscription ends at once if no time is left. Nothing is refunded automatically.",
    invalid: 'Days must be a whole number from -36500 to 36500, except 0.',
    days: '{count} days',
    shortened: 'Subscription shortened',
    nothingToShorten: 'You have no running subscription of this plan. The code was not used.',
  },
}
