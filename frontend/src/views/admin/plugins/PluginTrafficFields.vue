<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PluginTrafficLimits } from '@/api/admin/plugins.types'
import type { AdminGroup } from '@/api/groups.types'
import GroupSelector from '@/components/common/GroupSelector.vue'
import Input from '@/components/common/Input.vue'
import SettingRow from '@/components/common/settings/SettingRow.vue'
import SettingsSection from '@/components/common/settings/SettingsSection.vue'

// PluginTrafficFields.vue edits which groups a plugin may inspect and what happens to
// a request when the plugin fails. Nothing is inspected until a group is selected, so
// the empty selection is the default. The quota form owns saving and passes the policy
// of the backend; a missing policy stands for the same defaults that the backend uses.

// Props supplies the accepted policy and the groups that can be selected.
const props = defineProps<{
  value?: PluginTrafficLimits // Accepted policy; absent while it has default values.
  groups: AdminGroup[] // Existing groups, including inactive ones.
  disabled?: boolean // Parent save prevents editing.
}>()
const { t } = useI18n()

// The bounds equal the backend's validation of one hook call.
const MIN_TIMEOUT_MS = 50
const MAX_TIMEOUT_MS = 10000
const FAILURE_POLICIES = ['reject', 'skip'] as const

// accepted resolves the defaults of an absent policy.
const accepted = computed<PluginTrafficLimits>(
  () => props.value ?? { group_ids: [], on_failure: 'reject', timeout_ms: 2000 },
)
const groupIds = ref<number[]>([])
const onFailure = ref<PluginTrafficLimits['on_failure']>('reject')
const timeout = ref('')
const error = ref('')

/** reset replaces the draft by the accepted policy. */
function reset(): void {
  groupIds.value = [...accepted.value.group_ids]
  onFailure.value = accepted.value.on_failure
  timeout.value = String(accepted.value.timeout_ms)
  error.value = ''
}

/** validate returns the edited policy, or null after marking an invalid time limit.
 * Groups that no longer exist leave the selection with the next save.
 */
function validate(): PluginTrafficLimits | null {
  const value = Number(timeout.value)
  if (!/^\d+$/.test(timeout.value.trim()) || value < MIN_TIMEOUT_MS || value > MAX_TIMEOUT_MS) {
    error.value = t('admin.plugins.limits.traffic.invalidTimeout', {
      min: MIN_TIMEOUT_MS,
      max: MAX_TIMEOUT_MS,
    })
    return null
  }
  const existing = new Set(props.groups.map((group) => group.id))
  return {
    group_ids: groupIds.value.filter((id) => existing.has(id)),
    on_failure: onFailure.value,
    timeout_ms: value,
  }
}

// dirty compares the draft with the accepted policy; the order of groups has no meaning.
const dirty = computed(
  () =>
    groupIds.value.length !== accepted.value.group_ids.length ||
    groupIds.value.some((id) => !accepted.value.group_ids.includes(id)) ||
    onFailure.value !== accepted.value.on_failure ||
    timeout.value !== String(accepted.value.timeout_ms),
)

watch(accepted, reset, { immediate: true })
defineExpose({ validate, dirty, reset })
</script>

<template>
  <SettingsSection
    :title="t('admin.plugins.limits.traffic.title')"
    :hint="t('admin.plugins.limits.traffic.hint')"
  >
    <fieldset :disabled="disabled" class="space-y-2">
      <GroupSelector v-model="groupIds" :groups="groups" />
      <p class="input-hint">{{ t('admin.plugins.limits.traffic.groupsHint') }}</p>
    </fieldset>
    <fieldset :disabled="disabled" class="space-y-2">
      <legend class="input-label mb-2">{{ t('admin.plugins.limits.traffic.onFailure') }}</legend>
      <label
        v-for="policy in FAILURE_POLICIES"
        :key="policy"
        class="flex items-start gap-2 text-sm text-ink-ui"
      >
        <input
          v-model="onFailure"
          type="radio"
          name="plugin-traffic-failure"
          :value="policy"
          class="mt-0.5"
        />
        <span
          >{{ t(`admin.plugins.limits.traffic.policies.${policy}.name`)
          }}<span class="input-hint block">{{
            t(`admin.plugins.limits.traffic.policies.${policy}.description`)
          }}</span></span
        >
      </label>
    </fieldset>
    <div :data-invalid="!!error">
      <SettingRow
        id="plugin-traffic-timeout"
        label-for="plugin-traffic-timeout"
        :label="t('admin.plugins.limits.traffic.timeout')"
        :hint="t('admin.plugins.limits.traffic.timeoutHint')"
        field
      >
        <Input
          id="plugin-traffic-timeout"
          v-model="timeout"
          inputmode="numeric"
          :disabled="disabled"
          :error="error"
          @update:model-value="error = ''"
        />
      </SettingRow>
    </div>
  </SettingsSection>
</template>
