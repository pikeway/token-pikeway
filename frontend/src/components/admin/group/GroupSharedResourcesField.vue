<template>
  <TextArea
    :id="`${idPrefix}-shared-upstream-resources`"
    v-model="text"
    :label="t('admin.groups.settings.sharedUpstreamResources')"
    :hint="t('admin.groups.settings.sharedUpstreamResourcesHint')"
    placeholder="vs_abc123"
  />
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { GroupRoutingPolicy } from '@/api/groups.types'
import TextArea from '@/components/common/TextArea.vue'

// GroupSharedResourcesField.vue edits the upstream resources that all users of a group may
// name in requests, one ID per line. An empty field removes the setting, which shares nothing.

// model is the parent-owned routing policy draft; other feature settings are preserved.
const model = defineModel<GroupRoutingPolicy>({ required: true })
// props namespaces the form identifier.
defineProps<{ idPrefix: string }>()
// t resolves the field copy in the current application language.
const { t } = useI18n()

// storedIds reads the saved list and ignores values of any other shape.
function storedIds(): string[] {
  const value = model.value.features_config.shared_upstream_resources
  return Array.isArray(value) ? value.filter((id): id is string => typeof id === 'string') : []
}

// enteredIds lists the distinct nonempty lines of the field.
function enteredIds(): string[] {
  return [...new Set(text.value.split('\n').map((line) => line.trim()))].filter(Boolean)
}

// text keeps unfinished lines while the administrator types.
const text = ref(storedIds().join('\n'))

watch(text, () => {
  const ids = enteredIds()
  if (ids.join('\n') === storedIds().join('\n')) return
  const features = { ...model.value.features_config }
  delete features.shared_upstream_resources
  if (ids.length > 0) features.shared_upstream_resources = ids
  model.value = { ...model.value, features_config: features }
})

// Another group or a reset draft replaces the text; the field's own edits do not.
watch(
  () => storedIds().join('\n'),
  (stored) => {
    if (stored !== enteredIds().join('\n')) text.value = stored
  },
)
</script>
