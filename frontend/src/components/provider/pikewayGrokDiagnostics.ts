// pikewayGrokDiagnostics.ts compares editable mappings with advisory saved catalog IDs.
import type { PikewayGrokDiagnostics } from '@/api/admin/pikewayGrokDiagnostics.types'
import type { ModelMappingRow } from '@/utils/modelMappingRules'

export type PikewayGrokMappingStatus = 'listed' | 'not_listed' | 'unverifiable'

export function pikewayGrokMappingStatus(
  row: ModelMappingRow,
  diagnostics: PikewayGrokDiagnostics | null,
  sourceChanged = false,
): PikewayGrokMappingStatus {
  const target = row.to.trim()
  const lower = target.toLowerCase()
  if (
    !target ||
    row.from.includes('*') ||
    target.includes('*') ||
    sourceChanged ||
    lower === 'grok' ||
    lower === 'grok-latest' ||
    /(?:imagine|image|video|voice|audio|realtime|(?:^|[-/])tts|(?:^|[-/])stt)/i.test(target)
  )
    return 'unverifiable'
  if (diagnostics?.state !== 'fresh' && diagnostics?.state !== 'stale') return 'unverifiable'
  // Custom identifiers retain exact case; catalog membership is not a family alias.
  if (diagnostics.models.includes(target)) return 'listed'
  return diagnostics.state === 'fresh' && /^grok-\d/i.test(target) ? 'not_listed' : 'unverifiable'
}

// Only a provider identity change or reopening resets a Grok edit session.
// Periodic observations and same-account token rotation keep its current drafts.
export function pikewayShouldHydrateProvider(
  current: { id: number; platform: string; type: string },
  previous: { id: number; platform: string; type: string } | null,
  reopened: boolean,
): boolean {
  return (
    reopened ||
    current.platform !== 'grok' ||
    !previous ||
    current.id !== previous.id ||
    current.platform !== previous.platform ||
    current.type !== previous.type
  )
}
