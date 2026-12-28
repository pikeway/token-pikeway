<template>
  <div class="flex items-center" :title="t('poolStatus.columnHint')">
    <Toggle
      size="sm"
      :model-value="visible"
      :disabled="saving"
      :aria-label="t('poolStatus.column')"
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

// PoolVisibleToggle.vue is a Pikeway addition: the "show the pool to users" cell of the
// administrator groups table.

const props = defineProps<{ groupId: number }>()
const { t } = useI18n()
const appStore = useAppStore()
const pool = usePoolVisibility()
const saving = ref(false)
const visible = computed(() => pool.isVisible(props.groupId))

onMounted(() => pool.ensureLoaded())

async function set(value: boolean) {
  saving.value = true
  try {
    await pool.setVisible(props.groupId, value)
    appStore.showSuccess(t(value ? 'poolStatus.shown' : 'poolStatus.hidden'))
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, t('common.error')))
  } finally {
    saving.value = false
  }
}
</script>
