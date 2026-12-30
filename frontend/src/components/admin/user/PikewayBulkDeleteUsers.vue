<template>
  <button
    v-if="selectedIds.length"
    class="btn btn-danger"
    data-test="pikeway-bulk-delete-users"
    :disabled="busy"
    @click="open"
    >{{ t('pikewayBulk.deleteUsers', { count: selectedIds.length }) }}</button
  >
  <BaseDialog
    :show="show"
    :title="t('pikewayBulk.deleteTitle')"
    :close-on-escape="!busy"
    @close="close"
  >
    <div class="space-y-4">
      <p class="text-sm text-ink-secondary">{{
        t('pikewayBulk.deleteHint', { count: targets.length })
      }}</p>
      <p class="break-words font-mono text-sm text-ink">{{
        targets.map((id) => `#${id}`).join(', ')
      }}</p>
      <label class="flex items-start gap-2 text-sm text-ink-ui"
        ><input
          v-model="confirmed"
          type="checkbox"
          :disabled="busy"
          data-test="bulk-delete-confirm"
        />{{ t('pikewayBulk.confirmDelete') }}</label
      >
      <p v-if="summary" role="status" class="text-sm text-ink">{{ summary }}</p>
      <ul
        v-if="failures.length"
        role="alert"
        class="space-y-2 text-sm text-red-600 dark:text-red-400"
        ><li v-for="failure in failures" :key="failure.id" class="break-words"
          >#{{ failure.id }}: {{ failure.message }}</li
        ></ul
      >
    </div>
    <template #footer>
      <button class="btn btn-secondary" :disabled="busy" @click="close">{{
        t('common.close')
      }}</button>
      <button
        class="btn btn-danger"
        :disabled="busy || !confirmed || !targets.length"
        data-test="bulk-delete-submit"
        @click="submit"
        >{{ busy ? t('common.processing') : t('common.delete') }}</button
      >
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { pikewayRunBulk } from '@/api/pikewayBulk'
import { extractApiErrorMessage } from '@/utils/apiError'
import BaseDialog from '@/components/common/BaseDialog.vue'

// PikewayBulkDeleteUsers.vue confirms immutable deletion targets and preserves each failed user for an explicit retry.

const props = defineProps<{ selectedIds: number[] }>()
const emit = defineEmits<{ completed: [ids: number[]] }>()
const { t } = useI18n()
const show = ref(false)
const busy = ref(false)
const confirmed = ref(false)
const targets = ref<number[]>([])
const summary = ref('')
const failures = ref<Array<{ id: number; message: string }>>([])
function open() {
  targets.value = [...new Set(props.selectedIds)]
  summary.value = ''
  failures.value = []
  confirmed.value = false
  show.value = true
}
function close() {
  if (!busy.value) show.value = false
}
async function submit() {
  if (busy.value || !confirmed.value || !targets.value.length) return
  busy.value = true
  try {
    const results = await pikewayRunBulk(targets.value, (id) => adminAPI.users.delete(id))
    const succeeded = results.filter((result) => result.success).map((result) => result.id)
    failures.value = results
      .filter((result) => !result.success)
      .map((result) => ({
        id: result.id,
        message: extractApiErrorMessage(result.error, t('admin.users.failedToDelete')),
      }))
    targets.value = failures.value.map((result) => result.id)
    summary.value = t('pikewayBulk.result', {
      success: succeeded.length,
      failed: failures.value.length,
    })
    confirmed.value = false
    emit('completed', succeeded)
  } finally {
    busy.value = false
  }
}
</script>
