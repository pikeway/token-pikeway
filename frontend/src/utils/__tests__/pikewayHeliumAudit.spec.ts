import { describe, expect, it } from 'vitest'
import { pikewayShowModelMismatch } from '../pikewayHeliumAudit'

// pikewayHeliumAudit.spec.ts verifies legacy Helium aliases without concealing real substitutions.

describe('Helium model audit', () => {
  it.each([
    ['gemini-helium-high', 'gemini-4-helium', false],
    ['models/Gemini-Helium-XHIGH', ' models/gemini-4-helium ', false],
    ['gemini-4-helium-low', 'gemini-helium', false],
    ['gemini-helium-high', 'gemini-4-helium-low', true],
    ['gemini-helium', 'gemini-4-helium-high', true],
    ['gemini-helium-high', 'gemini-4-neon', true],
  ])('%s -> %s', (upstream_model, upstream_response_model, expected) => {
    expect(
      pikewayShowModelMismatch({
        model: 'alias',
        upstream_model,
        upstream_response_model,
        upstream_model_mismatch: true,
      }),
    ).toBe(expected)
  })
})
