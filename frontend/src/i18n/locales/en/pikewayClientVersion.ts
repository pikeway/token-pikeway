/** pikewayClientVersion.ts labels administrator client release controls. */
export default {
  pikewayClientVersion: {
    title: 'Claude client version',
    description: 'Manage the outgoing version default. Saved changes apply to new requests.',
    auto: 'Synchronize stable releases',
    autoHint:
      'Check official releases hourly. Failures retain the previous version without downgrading.',
    manual: 'Pinned version',
    manualHint:
      'Enter a three-part version. Leave blank for the synchronized version, then deployment defaults.',
    synced: 'Last synchronized version',
    effective: 'Effective version',
    loadError: 'Unable to load client version settings.',
    saveError: 'Unable to save client version settings.',
  },
}
