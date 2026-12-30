// pikewayGrokDiagnostics.ts supplies advisory model catalog labels.
export default {
  title: 'Grok model catalog',
  advisory:
    'Catalog observations are advisory. A missing model does not block requests or change your mappings.',
  fresh: 'Current catalog',
  stale: 'Catalog expired',
  source_changed: 'Catalog source changed',
  unknown: 'Catalog unavailable',
  listed: 'Listed',
  not_listed: 'Not listed',
  unverifiable: 'Cannot verify',
  details: 'Catalog details',
  history: 'Historical catalog details',
  refresh: 'Refresh diagnostics',
  sync: 'Sync catalog',
  loading: 'Loading…',
  failed: 'Could not refresh the catalog diagnostics.',
  saveFirst: 'Save connection changes before syncing. Draft mappings and selections are preserved.',
  draft: 'Statuses compare your current draft with the saved connection catalog.',
  fetched: 'Observed at',
  attempt: 'Last attempt',
  empty: 'No observed model IDs.',
}
