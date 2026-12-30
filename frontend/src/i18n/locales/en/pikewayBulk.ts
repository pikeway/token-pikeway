// pikewayBulk.ts provides English labels for confirmed bulk credential and user operations.
export default {
  pikewayBulk: {
    keysTitle: 'Edit selected API keys',
    editKeys: 'Edit selected ({count})',
    selectKey: 'Select key {name}',
    clear: 'Clear selection',
    keyHint:
      '{count} keys selected. Only checked fields will change. Routing changes replace the selected keys’ ordinary group or composite mappings. Existing subscription and team restrictions still apply.',
    limitHint:
      '0 removes this key limit. Amounts use the same balance unit as the individual key editor.',
    ipHint: 'One IP or CIDR per line. An empty list clears this restriction.',
    confirmKeys: 'Apply the checked fields to these {count} keys. Each key is saved separately.',
    result: '{success} succeeded; {failed} failed. Failed records remain selected for retry.',
    optionsFailed: 'Could not load group or subscription choices.',
    invalidLimit:
      'Enter a finite nonnegative limit. Request limits must be integers no greater than 2147483647.',
    chooseFields: 'Check at least one field to update.',
    managed: 'System-managed keys cannot be edited in bulk.',
    deleteUsers: 'Delete selected ({count})',
    deleteTitle: 'Delete selected users',
    deleteHint:
      'Delete these {count} selected users, including selections from other pages. Account deletion cannot be undone. Each request is subject to existing administrator and ownership checks.',
    confirmDelete: 'I confirm deletion of the users listed above.',
  },
}
