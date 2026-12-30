// pikewayGrokDiagnostics.types.ts defines administrator-only advisory catalog observations.
export type PikewayGrokCatalogState = 'fresh' | 'stale' | 'source_changed' | 'unknown'
export interface PikewayGrokDiagnostics {
  state: PikewayGrokCatalogState
  models: string[]
  fetched_at?: string
  expires_at?: string
  last_attempt?: { started_at: string; finished_at: string; status: string }
}
