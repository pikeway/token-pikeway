// pikewayFormat.ts bounds byte units for fractional and extreme positive sizes.

export function pikewayByteUnitIndex(bytes: number, unitCount: number): number {
  return Math.max(0, Math.min(unitCount - 1, Math.floor(Math.log(bytes) / Math.log(1024))))
}
