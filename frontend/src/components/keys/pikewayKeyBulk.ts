import { computed, reactive, watch, type Ref } from 'vue'
import type { ApiKey, UpdateApiKeyRequest } from '@/api/keys.types'
import { useTableSelection } from '@/composables/useTableSelection'
import { keysAPI } from '@/api/keys'
import { pikewayRunBulk } from '@/api/pikewayBulk'

// pikewayKeyBulk.ts retains selected key snapshots across pages and applies checked patches through existing authorization.

export function usePikewayKeyBulk(
  rows: Ref<ApiKey[]>,
  scope: Ref<'personal' | 'team'>,
  reload: () => Promise<void>,
) {
  const selection = useTableSelection({ rows, getId: (key) => key.id })
  const snapshots = reactive(new Map<number, ApiKey>())
  watch(
    [rows, selection.selectedIds],
    () => {
      const selected = new Set(selection.selectedIds.value)
      for (const id of snapshots.keys()) if (!selected.has(id)) snapshots.delete(id)
      for (const row of rows.value) if (selected.has(row.id)) snapshots.set(row.id, row)
    },
    { flush: 'sync' },
  )
  watch(
    scope,
    () => {
      selection.clear()
      snapshots.clear()
    },
    { flush: 'sync' },
  )
  return reactive({
    ids: selection.selectedIds,
    keys: computed(() => selection.selectedIds.value.flatMap((id) => snapshots.get(id) ?? [])),
    setIds: (ids: Array<string | number>) =>
      selection.setSelectedIds(ids.filter((id): id is number => typeof id === 'number')),
    clear: selection.clear,
    completed: async (ids: number[]) => {
      selection.removeMany(ids)
      if (ids.length) await reload()
    },
  })
}

export function pikewayUpdateKeys(
  keys: ApiKey[],
  patch: UpdateApiKeyRequest,
  messages: { managed: string; locked: string },
) {
  const targets = new Map(keys.map((key) => [key.id, key]))
  return pikewayRunBulk([...targets.keys()], async (id) => {
    const key = targets.get(id)!
    if (key.managed_by) throw new Error(messages.managed)
    if (patch.status && key.team_owner_disabled) throw new Error(messages.locked)
    return keysAPI.update(id, structuredClone(patch))
  })
}
