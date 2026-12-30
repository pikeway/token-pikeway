<template>
  <SettingToggleRow
    :id="`${idPrefix}-expose-response-model`"
    v-model="enabled"
    :label="t('exposeResponseModel')"
    :hint="t('exposeResponseModelHint')"
    setting="expose_response_model"
  />
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { GroupRoutingPolicy } from '@/api/groups.types'
import SettingToggleRow from '@/components/common/settings/SettingToggleRow.vue'
import { pikewayResponseModelMessages } from './pikewayResponseModelMessages'

// PikewayResponseModelToggle.vue edits the group disclosure opt-in while preserving
// independent feature settings and retaining a private default for older groups.

// props carries the parent-owned policy and form identity.
const props = defineProps<{
  modelValue: GroupRoutingPolicy // Parent-owned routing policy draft.
  idPrefix: string // Form identifier namespace.
}>()
// emit publishes a replacement draft without mutating its input.
const emit = defineEmits<{
  'update:modelValue': [value: GroupRoutingPolicy] // Updated draft with preserved feature keys.
}>()
// t resolves component-local copy in the current application language.
const { t } = useI18n({ useScope: 'local', messages: pikewayResponseModelMessages })
// enabled keeps disclosure private until explicitly selected.
const enabled = computed({
  get: () => props.modelValue.features_config.expose_response_model === true,
  set: (value: boolean) =>
    emit('update:modelValue', {
      ...props.modelValue,
      features_config: { ...props.modelValue.features_config, expose_response_model: value },
    }),
})
</script>
