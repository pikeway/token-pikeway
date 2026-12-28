import { reactive } from 'vue'
import {
  getProfitControlRules,
  setProfitControlRule,
  type ProfitControlRule,
} from '@/api/pikewayProfitControl'

// usePikewayProfitControl.ts is a Pikeway addition: the margin rule being edited in the group form.
// The fields show it, the form's submit saves it. Only one group form is open at a time.

const draft = reactive({
  enabled: false,
  margin: 0, // percent
  buffer: 0, // percent
  ready: false, // false until the stored rule is known, so it is never overwritten blindly
  failed: false,
})
let stored = ''
let opening = 0

const percent = (fraction: number) => Number((fraction * 100).toFixed(4))
const fraction = (value: number) => Number((value / 100).toFixed(6))
const rule = (): ProfitControlRule => ({
  enabled: draft.enabled,
  min_margin: fraction(Number(draft.margin)),
  safety_buffer: fraction(Number(draft.buffer)),
})

function show(value?: ProfitControlRule) {
  draft.enabled = value?.enabled ?? false
  draft.margin = percent(value?.min_margin ?? 0)
  draft.buffer = percent(value?.safety_buffer ?? 0)
  draft.ready = true
  stored = JSON.stringify(rule())
}

export function useProfitControl() {
  return {
    draft,
    /** Together they must leave something of the price. */
    isValid: () => {
      const { min_margin, safety_buffer } = rule()
      return min_margin >= 0 && safety_buffer >= 0 && min_margin + safety_buffer < 1
    },
    /** open loads the rule of a group; a new group starts without one. */
    async open(groupId?: number) {
      const turn = ++opening
      draft.ready = false
      draft.failed = false
      if (!groupId) return show()
      try {
        const rules = await getProfitControlRules()
        if (turn === opening) show(rules[groupId])
      } catch {
        if (turn === opening) draft.failed = true
      }
    },
    /** save stores a changed rule after the group itself was saved. */
    async save(groupId: number) {
      if (draft.ready && JSON.stringify(rule()) !== stored) {
        await setProfitControlRule(groupId, rule())
      }
    },
  }
}
