<template>
  <SettingToggleRow
    id="pikeway-codex-auto-reset"
    :model-value="modelValue.enabled"
    :label="t('codexAutoReset.enabled')"
    :hint="t('codexAutoReset.hint')"
    :help="t('codexAutoReset.help')"
    testid="codex-auto-reset"
    @update:model-value="change({ enabled: $event })"
  />
  <Collapse :open="modelValue.enabled" unmount-on-hide>
    <SettingsSubpanel>
      <div class="grid gap-4 md:grid-cols-2">
        <div v-for="field in fields" :key="field.use">
          <label class="flex items-center gap-2 text-sm text-gray-900 dark:text-white">
            <input
              type="checkbox"
              class="h-4 w-4 rounded-compact border-gray-300"
              :checked="modelValue[field.use]"
              :data-testid="`codex-auto-reset-${field.use}`"
              @change="change({ [field.use]: ($event.target as HTMLInputElement).checked })"
            />
            {{ t(`codexAutoReset.${field.use}`) }}
          </label>
          <input
            type="number"
            min="1"
            max="100"
            step="0.1"
            class="input mt-2"
            :aria-label="t(`codexAutoReset.${field.percent}`)"
            :value="modelValue[field.percent]"
            :disabled="!modelValue[field.use]"
            @input="change({ [field.percent]: Number(($event.target as HTMLInputElement).value) })"
          />
          <p class="input-hint">{{ t(`codexAutoReset.${field.percent}`) }}</p>
        </div>
      </div>
      <label class="mt-4 flex items-center gap-2 text-sm text-gray-900 dark:text-white">
        <input
          type="checkbox"
          class="h-4 w-4 rounded-compact border-gray-300"
          :checked="modelValue.beforeExpiry"
          data-testid="codex-auto-reset-beforeExpiry"
          @change="change({ beforeExpiry: ($event.target as HTMLInputElement).checked })"
        />
        {{ t('codexAutoReset.beforeExpiry') }}
      </label>
      <p class="input-hint">{{ t('codexAutoReset.beforeExpiryHint') }}</p>
      <p v-if="!isCodexAutoResetValid(modelValue)" class="input-hint">
        {{ t('codexAutoReset.invalid') }}
      </p>
      <p v-if="last" class="input-hint" data-testid="codex-auto-reset-state">{{ last }}</p>
    </SettingsSubpanel>
  </Collapse>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Collapse from '@/components/common/Collapse.vue'
import SettingsSubpanel from '@/components/common/settings/SettingsSubpanel.vue'
import SettingToggleRow from '@/components/common/settings/SettingToggleRow.vue'
import { isCodexAutoResetValid, type CodexAutoReset } from '@/utils/pikewayCodexAutoReset'

// CodexAutoResetFields.vue is a Pikeway addition: the automatic limit reset of a ChatGPT account in
// the provider edit form, with the result of the last check.

const props = defineProps<{ modelValue: CodexAutoReset; state?: unknown }>()
const emit = defineEmits<{ 'update:modelValue': [value: CodexAutoReset] }>()
const { t, te } = useI18n()
const fields = [
  { use: 'use7d', percent: 'percent7d' },
  { use: 'use5h', percent: 'percent5h' },
] as const

const change = (part: Partial<CodexAutoReset>) =>
  emit('update:modelValue', { ...props.modelValue, ...part })

const last = computed(() => {
  const state = props.state as
    | { status?: string; checked_at?: string; available_count?: number; error_code?: string }
    | undefined
  if (!state?.status || !state.checked_at) return ''
  const key = `codexAutoReset.status.${state.status}`
  const status = te(key) ? t(key) : state.status
  return t('codexAutoReset.last', {
    time: new Date(state.checked_at).toLocaleString(),
    status: state.error_code ? `${status} (${state.error_code})` : status,
    count: state.available_count ?? 0,
  })
})
</script>
