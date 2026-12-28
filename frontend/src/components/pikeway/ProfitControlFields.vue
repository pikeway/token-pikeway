<template>
  <SettingToggleRow
    :id="`${idPrefix}-profit-control`"
    v-model="draft.enabled"
    :label="t('profitControl.enabled')"
    :hint="draft.failed ? t('profitControl.loadFailed') : t('profitControl.enabledHint')"
    :help="t('profitControl.help')"
    :disabled="!draft.ready"
    setting="profit_control"
  />
  <Collapse :open="draft.enabled">
    <SettingsSubpanel>
      <div class="grid gap-4 md:grid-cols-2">
        <div v-for="field in fields" :key="field">
          <label :for="`${idPrefix}-profit-${field}`" class="input-label">{{
            t(`profitControl.${field}`)
          }}</label>
          <input
            :id="`${idPrefix}-profit-${field}`"
            v-model.number="draft[field]"
            type="number"
            min="0"
            max="99.99"
            step="0.01"
            required
            class="input"
            :disabled="!draft.ready || !draft.enabled"
          />
          <p class="input-hint">{{ t(`profitControl.${field}Hint`) }}</p>
        </div>
      </div>
      <p class="input-hint" data-testid="profit-control-limit">
        {{
          control.isValid()
            ? t('profitControl.limit', { limit: limit })
            : t('profitControl.invalid')
        }}
      </p>
    </SettingsSubpanel>
  </Collapse>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Collapse from '@/components/common/Collapse.vue'
import SettingsSubpanel from '@/components/common/settings/SettingsSubpanel.vue'
import SettingToggleRow from '@/components/common/settings/SettingToggleRow.vue'
import { useProfitControl } from '@/composables/usePikewayProfitControl'

// ProfitControlFields.vue is a Pikeway addition: the margin rule in the group form. The highest
// allowed cost multiplier is shown for the group's own price, before user prices and peak hours.

const props = defineProps<{ idPrefix: string; rate: number }>()
const { t } = useI18n()
const control = useProfitControl()
const draft = control.draft
const fields = ['margin', 'buffer'] as const
const limit = computed(() =>
  Number(
    ((Number(props.rate) || 0) * (1 - (Number(draft.margin) + Number(draft.buffer)) / 100)).toFixed(
      6,
    ),
  ),
)
</script>
