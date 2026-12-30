import { ref } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { AdminUser } from '@/api/admin/users.types'
import { pikewayToggleUserStatus } from '../pikewayUserStatus'

// pikewayUserStatus.spec.ts verifies narrow row updates, rejected mutations, duplicate clicks, and in-flight list revalidation.

const { toggleStatus } = vi.hoisted(() => ({ toggleStatus: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { users: { toggleStatus } } }))
const user = () =>
  ({
    id: 1,
    status: 'active',
    updated_at: 'before',
    current_concurrency: 9,
    subscriptions: [{ id: 3 }],
    notes: 'keep',
  }) as unknown as AdminUser

describe('Pikeway in-place user status', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })
  it('updates status and timestamp only while preserving row identity and list-only values', async () => {
    const rows = ref([user()])
    const original = rows.value[0]!
    const reload = vi.fn()
    toggleStatus.mockResolvedValue({
      id: 1,
      status: 'disabled',
      updated_at: 'after',
      notes: 'overwrite',
      current_concurrency: 0,
    })
    await pikewayToggleUserStatus(original, rows, ref(false), reload)
    expect(rows.value[0]).toBe(original)
    expect(original).toMatchObject({
      status: 'disabled',
      updated_at: 'after',
      current_concurrency: 9,
      notes: 'keep',
      subscriptions: [{ id: 3 }],
    })
    expect(reload).not.toHaveBeenCalled()
  })
  it('leaves failed rows unchanged and allows the next attempt', async () => {
    const rows = ref([user()])
    const reload = vi.fn()
    toggleStatus
      .mockRejectedValueOnce(new Error('denied'))
      .mockResolvedValueOnce({ status: 'disabled', updated_at: 'after' })
    await expect(pikewayToggleUserStatus(rows.value[0]!, rows, ref(false), reload)).rejects.toThrow(
      'denied',
    )
    expect(rows.value[0]!.status).toBe('active')
    await pikewayToggleUserStatus(rows.value[0]!, rows, ref(false), reload)
    expect(rows.value[0]!.status).toBe('disabled')
  })
  it('patches the latest row and revalidates a list still loading when the mutation finishes', async () => {
    let resolve!: (value: Partial<AdminUser>) => void
    toggleStatus.mockReturnValue(
      new Promise((done) => {
        resolve = done
      }),
    )
    const rows = ref([user()])
    const reload = vi.fn().mockResolvedValue(undefined)
    const loading = ref(false)
    const pending = pikewayToggleUserStatus(rows.value[0]!, rows, loading, reload)
    await pikewayToggleUserStatus(rows.value[0]!, rows, loading, reload)
    expect(toggleStatus).toHaveBeenCalledOnce()
    rows.value = [{ ...user(), current_concurrency: 15 }]
    loading.value = true
    resolve({ status: 'disabled', updated_at: 'after' })
    await pending
    expect(rows.value[0]).toMatchObject({ status: 'disabled', current_concurrency: 15 })
    expect(reload).toHaveBeenCalledOnce()
  })
})
