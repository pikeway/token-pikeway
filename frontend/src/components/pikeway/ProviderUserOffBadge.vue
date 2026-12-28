<template>
  <template v-if="off">
    <button
      type="button"
      class="badge badge-gray cursor-pointer whitespace-nowrap text-xs"
      :title="t('poolStatus.userSwitch.adminBadgeHint', { time })"
      @click="confirming = true"
    >
      {{ t('poolStatus.userSwitch.adminBadge') }}
    </button>
    <ConfirmDialog
      :show="confirming"
      :title="t('poolStatus.userSwitch.restoreTitle')"
      :message="t('poolStatus.userSwitch.restoreMessage', { name: provider.name })"
      :confirm-text="t('poolStatus.userSwitch.restoreConfirm')"
      @confirm="restore"
      @cancel="confirming = false"
    />
  </template>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import { restorePoolAccount } from '@/api/pikewayPoolStatus'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'

// ProviderUserOffBadge.vue is a Pikeway addition: it shows in the provider list that a
// customer switched the provider off, and lets the administrator undo it.

const props = defineProps<{ provider: { id: number; name: string; extra?: object | null } }>()
const { t, locale } = useI18n()
const appStore = useAppStore()
const confirming = ref(false)
const restored = ref(false)
const extra = computed(() => (props.provider.extra ?? {}) as Record<string, unknown>)
const off = computed(() => extra.value.pikeway_user_off === true && !restored.value)
const time = computed(() => {
  const at = extra.value.pikeway_user_off_at
  return typeof at === 'string' ? new Date(at).toLocaleString(locale.value) : ''
})
// The row object is replaced when the list reloads; trust the server again then.
watch(
  () => props.provider,
  () => {
    restored.value = false
  },
)

async function restore() {
  confirming.value = false
  try {
    await restorePoolAccount(props.provider.id)
    restored.value = true
    appStore.showSuccess(t('poolStatus.userSwitch.restored'))
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, t('common.error')))
  }
}
</script>
