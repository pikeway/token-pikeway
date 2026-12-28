<template>
  <div class="w-28" :title="t('antigravityGate.columnHint')">
    <Select
      :model-value="gate.isLoaded() ? gate.modeOf(groupId) : null"
      :options="options"
      :disabled="saving || !gate.isLoaded()"
      :searchable="false"
      :aria-label="t('antigravityGate.column')"
      @update:model-value="set"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import type { AntigravityGateMode } from '@/api/pikewayAntigravityGate'
import { useAntigravityGate } from '@/composables/usePikewayAntigravityGate'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'

// AntigravityGateSelect.vue is a Pikeway addition: the "Antigravity clients only" cell of the
// administrator groups table.

const props = defineProps<{ groupId: number }>()
const { t } = useI18n()
const appStore = useAppStore()
const gate = useAntigravityGate()
const saving = ref(false)
const options = computed(() =>
  (['off', 'log', 'block'] as const).map((value) => ({
    value,
    label: t(`antigravityGate.${value}`),
  })),
)

function fail(err: unknown) {
  appStore.showError(extractApiErrorMessage(err, t('common.error')))
}

onMounted(() => {
  gate.ensureLoaded().catch(fail)
})

async function set(value: string | number | boolean | null) {
  saving.value = true
  try {
    await gate.setMode(props.groupId, value as AntigravityGateMode)
    appStore.showSuccess(t(`antigravityGate.saved.${value}`))
  } catch (err: unknown) {
    fail(err)
  } finally {
    saving.value = false
  }
}
</script>
