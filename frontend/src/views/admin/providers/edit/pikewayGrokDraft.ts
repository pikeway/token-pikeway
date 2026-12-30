// pikewayGrokDraft.ts captures only connection draft inputs used by saved catalog synchronization.
export function pikewayGrokConnectionDraft(value: {
  apiKey: string
  base: string
  customEnabled: boolean
  customBase: string
  proxy: number | null | undefined
  headersEnabled: boolean
  headers: unknown
  tlsEnabled: boolean
  tlsProfile: number | null | undefined
  tlsRouter: number | null | undefined
}): string {
  return JSON.stringify(value)
}
