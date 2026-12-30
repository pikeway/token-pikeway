import { describe, expect, it } from 'vitest'
import { formatBytes } from '../format'

// pikewayFormat.spec.ts protects byte-unit selection for fractional positive sizes.

describe('Pikeway byte formatting', () => {
  it.each([
    [0, '0 B'],
    [0.5, '0.5 B'],
    [1, '1 B'],
    [1024, '1 KB'],
    [1536, '1.5 KB'],
  ])('formats %s as %s', (bytes, expected) => expect(formatBytes(Number(bytes))).toBe(expected))
})
