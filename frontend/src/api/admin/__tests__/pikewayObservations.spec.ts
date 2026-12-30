// pikewayObservations.spec.ts checks that failures and missing entries remain null rather than zero.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { WindowStats } from '../providers.types'
import { pikewayAttachTodayErrors } from '../pikewayObservations'

const { post } = vi.hoisted(() => ({ post: vi.fn() }))
vi.mock('../../client', () => ({ apiClient: { post } }))
beforeEach(() => {
  post.mockReset()
})

describe('Pikeway observed failures', () => {
  it('retains measured zero and leaves missing measurements unknown', async () => {
    post.mockResolvedValue({
      data: { status: 'observed', stats: { '1': { today_failed_attempts: 0 } } },
    })
    const stats: Record<string, WindowStats> = {
      '1': { requests: 1, tokens: 2, cost: 0 },
      '2': { requests: 0, tokens: 0, cost: 0 },
    }
    await pikewayAttachTodayErrors([1, 2], stats)
    expect(stats['1']!.upstream_failed_attempts).toBe(0)
    expect(stats['2']!.upstream_failed_attempts).toBeNull()
  })
  it('clears a prior value to unknown when the query fails', async () => {
    post.mockRejectedValue(new Error('query failed'))
    const stats: Record<string, WindowStats> = {
      '1': { requests: 0, tokens: 0, cost: 0, upstream_failed_attempts: 10 },
    }
    await pikewayAttachTodayErrors([1], stats)
    expect(stats['1']!.upstream_failed_attempts).toBeNull()
  })
})
