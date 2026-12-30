// pikewayHeliumAudit.ts suppresses only known Helium tier/base alias false positives in legacy rows.

export function pikewayShowModelMismatch(row: {
  model: string
  upstream_model?: string | null
  upstream_response_model?: string | null
  upstream_model_mismatch?: boolean | null
}): boolean {
  if (!row.upstream_model_mismatch || !row.upstream_response_model) return false
  const sent = (row.upstream_model || row.model)
    .trim()
    .toLowerCase()
    .replace(/^models\//, '')
  const reported = row.upstream_response_model
    .trim()
    .toLowerCase()
    .replace(/^models\//, '')
  const heliumBase = reported === 'gemini-helium' || reported === 'gemini-4-helium'
  return !(
    heliumBase && /^gemini-(?:4-)?helium-(?:minimal|low|medium|high|xhigh|max|tiered)$/.test(sent)
  )
}
