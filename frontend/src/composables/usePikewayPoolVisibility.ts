import { reactive } from 'vue'
import {
  getPoolStatusConfig,
  setPoolGroupUserSwitch,
  setPoolGroupVisible,
} from '@/api/pikewayPoolStatus'

// usePikewayPoolVisibility.ts is a Pikeway addition: which groups show their pool to users
// and let them switch accounts. Every toggle on the page shares one copy.

const state = reactive({
  visible: new Set<number>(),
  userSwitch: new Set<number>(),
  loading: null as Promise<void> | null,
})

function withMember(set: Set<number>, id: number, member: boolean): Set<number> {
  const next = new Set(set)
  if (member) next.add(id)
  else next.delete(id)
  return next
}

export function usePoolVisibility() {
  return {
    isVisible: (id: number) => state.visible.has(id),
    canUserSwitch: (id: number) => state.userSwitch.has(id),
    ensureLoaded(force = false): Promise<void> {
      if (!state.loading || force) {
        state.loading = getPoolStatusConfig()
          .then((groups) => {
            state.visible = new Set(groups.filter((g) => g.visible).map((g) => g.id))
            state.userSwitch = new Set(groups.filter((g) => g.user_switch).map((g) => g.id))
          })
          .catch((err) => {
            state.loading = null
            throw err
          })
      }
      return state.loading.catch(() => undefined)
    },
    async setVisible(id: number, visible: boolean) {
      await setPoolGroupVisible(id, visible)
      state.visible = withMember(state.visible, id, visible)
      // Hiding the pool also revokes the switch on the server.
      if (!visible) state.userSwitch = withMember(state.userSwitch, id, false)
    },
    async setUserSwitch(id: number, allowed: boolean) {
      await setPoolGroupUserSwitch(id, allowed)
      state.userSwitch = withMember(state.userSwitch, id, allowed)
    },
  }
}
