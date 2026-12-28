import { describe, expect, it } from 'vitest'
import type { ContentModerationLog } from '@/api/admin/riskControl'
import { resultBadgeClass, resultLabel } from '../riskControlPresentation'

/**
 * riskControlPresentation.spec.ts checks how moderation rows are named in the risk center.
 */

const row = (value: Partial<ContentModerationLog>) => value as ContentModerationLog
const t = (key: string) => key

describe('risk-control results', () => {
  it('shows an upstream image refusal as a hit, not as a failed review', () => {
    const refusal = row({ action: 'image_safety', flagged: true, error: 'upstream_status=400' })
    expect(resultLabel(refusal, t)).toBe('admin.riskControl.action.imageSafety')
    expect(resultBadgeClass(refusal)).toContain('bg-pink-100')

    const failed = row({ action: 'allow', flagged: true, error: 'timeout' })
    expect(resultLabel(failed, t)).toBe('admin.riskControl.action.error')
    expect(resultBadgeClass(failed)).toContain('bg-amber-100')
  })
})
