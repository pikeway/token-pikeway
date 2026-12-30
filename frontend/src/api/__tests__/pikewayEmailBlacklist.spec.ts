import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  batchDisable,
  findBlacklistedEmailUsers,
  updateRegistrationEmailBlacklist,
} from '@/api/admin/pikewayEmailBlacklist'

/** pikewayEmailBlacklist.spec.ts verifies separate policy and explicitly confirmed account requests. */
const mocks = vi.hoisted(() => ({ post: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: mocks }))

beforeEach(() => vi.clearAllMocks())

describe('Pikeway email blacklist API', () => {
  it('saves an empty list without submitting an account mutation', async () => {
    mocks.put.mockResolvedValue({ data: { emails: [], added: [], max: 20000 } })
    await updateRegistrationEmailBlacklist([])
    expect(mocks.put).toHaveBeenCalledWith('/admin/settings/registration-email-blacklist', {
      emails: [],
    })
    expect(mocks.post).not.toHaveBeenCalled()
  })

  it('previews separately and submits explicit confirmation for disabling', async () => {
    mocks.post.mockResolvedValueOnce({ data: { items: [] } })
    await findBlacklistedEmailUsers(['test@example.com'])
    expect(mocks.post).toHaveBeenLastCalledWith('/admin/users/blacklist-matches', {
      emails: ['test@example.com'],
    })
    mocks.post.mockResolvedValueOnce({ data: { affected: 1 } })
    await batchDisable([1])
    expect(mocks.post).toHaveBeenLastCalledWith('/admin/users/batch-disable', {
      user_ids: [1],
      confirm: true,
    })
  })
})
