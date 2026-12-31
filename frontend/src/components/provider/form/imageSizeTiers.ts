// imageSizeTiers.ts defines the size tiers a provider can be limited to and maps
// them to provider extra settings.

// imageSizeTiers lists the tiers in the order they are shown and stored.
export const imageSizeTiers = ['1K', '2K', '4K'] as const

// ImageSizeTier names one accepted output size range.
export type ImageSizeTier = (typeof imageSizeTiers)[number]

// readImageSizeTiers returns the stored tiers; an empty list accepts every size.
export function readImageSizeTiers(extra?: Record<string, unknown> | null): ImageSizeTier[] {
  const stored = extra?.image_size_tiers
  return Array.isArray(stored) ? imageSizeTiers.filter((tier) => stored.includes(tier)) : []
}

// applyImageSizeTiers stores a limit and removes the setting when every size is accepted.
export function applyImageSizeTiers(
  extra: Record<string, unknown>,
  tiers: readonly ImageSizeTier[],
) {
  if (tiers.length > 0) extra.image_size_tiers = [...tiers]
  else delete extra.image_size_tiers
}
