import { reactive } from 'vue'
import {
  getAntigravityGateModes,
  setAntigravityGateMode,
  type AntigravityGateMode,
} from '@/api/pikewayAntigravityGate'

// usePikewayAntigravityGate.ts is a Pikeway addition: the gate mode of each group. Every cell of
// the page shares one copy, loaded once.

const state = reactive({
  modes: {} as Record<string, AntigravityGateMode>,
  loaded: false,
  loading: null as Promise<void> | null,
})

export function useAntigravityGate() {
  return {
    isLoaded: () => state.loaded,
    modeOf: (id: number): AntigravityGateMode => state.modes[id] ?? 'off',
    ensureLoaded(): Promise<void> {
      if (!state.loading) {
        state.loading = getAntigravityGateModes()
          .then((modes) => {
            state.modes = modes
            state.loaded = true
          })
          .catch((err) => {
            state.loading = null
            throw err
          })
      }
      return state.loading
    },
    async setMode(id: number, mode: AntigravityGateMode) {
      await setAntigravityGateMode(id, mode)
      state.modes = { ...state.modes, [id]: mode }
    },
  }
}
