// pikewayProfitControl.ts is a Pikeway addition: texts of the group margin rule.
export default {
  profitControl: {
    enabled: 'Profit control',
    enabledHint: 'Only use providers that leave the margin below. Only administrators see this.',
    help: "A provider may serve a request if its cost multiplier is at most the customer's multiplier x (1 - minimum margin - safety buffer). The customer's multiplier includes their own price for this group and peak hours, and is fixed when the request starts. If no provider qualifies, the request fails with 503.",
    margin: 'Minimum margin (%)',
    marginHint: "Share of the customer's price to keep.",
    buffer: 'Safety buffer (%)',
    bufferHint: 'Extra reserve for exchange rates, fees and rounding.',
    limit: "Highest provider cost multiplier at this group's price: {limit}",
    invalid: 'Margin and buffer must stay below 100% together.',
    loadFailed: 'Could not load the current setting. Reopen the form to change it.',
    saveFailed: 'The group was saved, but its profit control was not: {error}',
  },
}
