import { adminAPI } from '@/api/admin'
import type { AdminUser } from '@/api/admin/users.types'
import type { Ref } from 'vue'

// pikewayUserStatus.ts patches only status fields and replaces in-flight list reads after a successful mutation.

export async function pikewayUserDeletionCompleted(
  ids: number[],
  selectedIds: number[],
  setSelectedIds: (ids: number[]) => void,
  reload: () => Promise<void>,
) {
  setSelectedIds(selectedIds.filter((id) => !ids.includes(id)))
  if (ids.length) await reload()
}

const updating = new Set<number>()
export async function pikewayToggleUserStatus(
  user: AdminUser,
  rows: Ref<AdminUser[]>,
  loading: Ref<boolean>,
  reload: () => Promise<void>,
): Promise<AdminUser | undefined> {
  if (updating.has(user.id)) return
  updating.add(user.id)
  try {
    const updated = await adminAPI.users.toggleStatus(
      user.id,
      user.status === 'active' ? 'disabled' : 'active',
    )
    const current = rows.value.find((row) => row.id === user.id)
    if (current) {
      current.status = updated.status
      current.updated_at = updated.updated_at
    }
    if (loading.value) void reload()
    return updated
  } finally {
    updating.delete(user.id)
  }
}
