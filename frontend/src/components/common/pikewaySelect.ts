// pikewaySelect.ts keeps manual values available for short option lists and
// includes configured string values in picker search without changing other filters.

export function pikewaySelectSearchable(
  searchable: boolean | 'auto',
  creatable: boolean,
  optionCount: number,
): boolean {
  return searchable === 'auto' ? creatable || optionCount > 5 : searchable
}

export function pikewaySelectValueMatches(value: unknown, lowercaseQuery: string): boolean {
  return typeof value === 'string' && value.toLowerCase().includes(lowercaseQuery)
}
