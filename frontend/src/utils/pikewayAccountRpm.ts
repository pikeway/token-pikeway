// pikewayAccountRpm.ts is a Pikeway addition: the requests-per-minute limit (extra.base_rpm) of every
// provider except Claude OAuth and setup-token, whose own quota section edits the same key.

export function hasOwnRpmSection(platform: string, type: string): boolean {
  return platform === 'anthropic' && (type === 'oauth' || type === 'setup-token')
}

export function normalizeAccountRpm(value: unknown): number | null {
  const rpm = Math.floor(Number(value))
  return Number.isFinite(rpm) && rpm > 0 ? Math.min(rpm, 10000) : null
}

// applyAccountRpm puts a changed limit into an update payload, whose extra replaces the stored one.
export function applyAccountRpm(
  payload: { extra?: Record<string, unknown> },
  provider: { platform: string; type: string; base_rpm?: number | null; extra?: unknown },
  rpm: number | null,
): void {
  if (
    hasOwnRpmSection(provider.platform, provider.type) ||
    rpm === normalizeAccountRpm(provider.base_rpm)
  )
    return
  const extra = { ...((payload.extra ?? provider.extra ?? {}) as Record<string, unknown>) }
  if (rpm === null) delete extra.base_rpm
  else extra.base_rpm = rpm
  payload.extra = extra
}
