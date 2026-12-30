// pikewayEntitlements.ts labels confirmed subscription and offline payout operations.
export default {
  pikewayEntitlements: {
    bulk: 'Batch subscription action',
    bulkHelp:
      'Each selected subscription is processed independently. Results are saved for safe retries; failed items need a new operation to be attempted again.',
    action: 'Action',
    extend: 'Add or subtract days',
    reset_quota: 'Reset selected quota windows',
    revoke: 'Revoke subscription',
    restore: 'Restore revoked subscription',
    days: 'Days to add (negative values shorten validity)',
    confirmBulk: 'I confirm this action for every subscription ID shown above.',
    retryHelp:
      'The result is unconfirmed. Retry the original request with the same key; its targets and amount cannot be changed.',
    withdraw: 'Register offline withdrawal',
    withdrawHelp:
      'Record a payout already made outside this system. This deducts available commission and writes a receipt; it does not send money or credit account balance.',
    user: 'Recipient',
    available: 'Available commission',
    amount: 'Commission amount',
    all: 'Use all available commission',
    confirmWithdraw:
      'I confirm this payout was completed outside the system and the commission should be deducted.',
    storageRequired:
      'Session storage is required to preserve this payout request for safe retries.',
    transfer: 'Transfer to balance',
    type: 'Type',
  },
}
