<template>
  <div class="flex items-center" :title="blocked || t('poolStatus.userSwitch.columnHint')">
    <Toggle
      size="sm"
      :model-value="allowed"
      :disabled="saving || !!blocked"
      :aria-label="t('poolStatus.userSwitch.column')"
      @update:model-value="set"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import { usePoolVisibility } from '@/composables/usePikewayPoolVisibility'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'

// PoolUserSwitchToggle.vue is a Pikeway addition: the "users may switch accounts" cell of the
// administrator groups table.

const props = defineProps<{ groupId: number; exclusive: boolean }>()
const { t } = useI18n()
const appStore = useAppStore()
const pool = usePoolVisibility()
const saving = ref(false)
const blocked = computed(() => {
  if (!props.exclusive) return t('poolStatus.userSwitch.needsExclusive')
  return pool.isVisible(props.groupId) ? '' : t('poolStatus.userSwitch.needsVisible')
})
const allowed = computed(() => !blocked.value && pool.canUserSwitch(props.groupId))

onMounted(() => pool.ensureLoaded())

async function set(value: boolean) {
  saving.value = true
  try {
    await pool.setUserSwitch(props.groupId, value)
    appStore.showSuccess(
      t(value ? 'poolStatus.userSwitch.granted' : 'poolStatus.userSwitch.revoked'),
    )
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, t('common.error')))
  } finally {
    saving.value = false
  }
}
</script>
