<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import {
  pikewayBulkSubscriptions,
  pikewayDefinitiveFailure,
  type PikewayBulkInput,
  type PikewayBulkResult,
} from '@/api/admin/pikewayEntitlements'
import { extractApiErrorMessage } from '@/utils/apiError'
import { useAuthStore } from '@/stores/auth'

// PikewaySubscriptionBulk.vue confirms a selected batch and retains uncertain requests.
const props = defineProps<{ ids: Array<string | number> }>()
const emit = defineEmits<{ completed: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const storageKey = () => `pikeway.subscription-bulk.${auth.user?.id ?? 0}`
const show = ref(false)
const action = ref<PikewayBulkInput['action']>('extend')
const days = ref(1)
const daily = ref(true)
const weekly = ref(false)
const monthly = ref(false)
const confirmed = ref(false)
const busy = ref(false)
const error = ref('')
const result = ref<PikewayBulkResult | null>(null)
const pending = ref<{ key: string; body: PikewayBulkInput } | null>(null)
onMounted(() => {
  try {
    pending.value = JSON.parse(sessionStorage.getItem(storageKey()) || 'null')
  } catch {
    /* No persisted request is available. */
  }
})
const ids = computed(() => [...new Set(props.ids.map(Number))])
const valid = computed(
  () =>
    ids.value.length > 0 &&
    ids.value.length <= 100 &&
    (action.value !== 'extend' ||
      (Number.isInteger(days.value) && days.value !== 0 && Math.abs(days.value) <= 36500)) &&
    (action.value !== 'reset_quota' || daily.value || weekly.value || monthly.value),
)

// submit freezes the exact confirmed request before sending; uncertain responses
// leave it available even after selection or visible dialog state changes.
async function submit() {
  if (busy.value || (!pending.value && (!valid.value || !confirmed.value))) return
  if (!pending.value) {
    const command = {
      key: crypto.randomUUID(),
      body: {
        subscription_ids: ids.value,
        action: action.value,
        days: days.value,
        daily: daily.value,
        weekly: weekly.value,
        monthly: monthly.value,
        confirm: true as const,
      },
    }
    try {
      sessionStorage.setItem(storageKey(), JSON.stringify(command))
    } catch {
      error.value = t('pikewayEntitlements.storageRequired')
      return
    }
    pending.value = command
  }
  busy.value = true
  error.value = ''
  try {
    result.value = await pikewayBulkSubscriptions(pending.value.body, pending.value.key)
    sessionStorage.removeItem(storageKey())
    pending.value = null
    confirmed.value = false
    emit('completed')
  } catch (e) {
    error.value = extractApiErrorMessage(e)
    if (pikewayDefinitiveFailure(e)) {
      sessionStorage.removeItem(storageKey())
      pending.value = null
    }
  } finally {
    busy.value = false
  }
}

function open() {
  try {
    pending.value = JSON.parse(sessionStorage.getItem(storageKey()) || 'null')
  } catch {
    /* Keep any in-memory command if storage is unavailable. */
  }
  if (pending.value) {
    action.value = pending.value.body.action
    days.value = pending.value.body.days ?? 1
    daily.value = pending.value.body.daily ?? false
    weekly.value = pending.value.body.weekly ?? false
    monthly.value = pending.value.body.monthly ?? false
  }
  show.value = true
  if (!pending.value) {
    result.value = null
    error.value = ''
    confirmed.value = false
  }
}
</script>

<template>
  <button class="btn btn-secondary" :disabled="!ids.length && !pending" @click="open"
    >{{ t('pikewayEntitlements.bulk') }} ({{
      pending?.body.subscription_ids.length ?? ids.length
    }})</button
  >
  <BaseDialog :show="show" :title="t('pikewayEntitlements.bulk')" @close="show = false">
    <div class="space-y-4">
      <p>{{ t('pikewayEntitlements.bulkHelp') }}</p>
      <p class="break-words font-mono">{{ (pending?.body.subscription_ids ?? ids).join(', ') }}</p>
      <fieldset :disabled="!!pending || busy" class="space-y-3">
        <select v-model="action" class="input" :aria-label="t('pikewayEntitlements.action')">
          <option
            v-for="item in ['extend', 'reset_quota', 'revoke', 'restore'] as const"
            :key="item"
            :value="item"
            >{{ t(`pikewayEntitlements.${item}`) }}</option
          >
        </select>
        <label v-if="action === 'extend'" class="block"
          >{{ t('pikewayEntitlements.days')
          }}<input v-model.number="days" class="input" type="number" min="-36500" max="36500"
        /></label>
        <div v-if="action === 'reset_quota'" class="flex gap-4">
          <label
            ><input v-model="daily" type="checkbox" /> {{ t('admin.subscriptions.daily') }}</label
          >
          <label
            ><input v-model="weekly" type="checkbox" /> {{ t('admin.subscriptions.weekly') }}</label
          >
          <label
            ><input v-model="monthly" type="checkbox" />
            {{ t('admin.subscriptions.monthly') }}</label
          >
        </div>
        <label class="block"
          ><input v-model="confirmed" type="checkbox" />
          {{ t('pikewayEntitlements.confirmBulk') }}</label
        >
      </fieldset>
      <p v-if="pending">{{ t('pikewayEntitlements.retryHelp') }}</p>
      <p v-if="error" role="alert" class="text-red-600">{{ error }}</p>
      <ul v-if="result" class="space-y-1">
        <li v-for="item in result.results" :key="item.subscription_id"
          >#{{ item.subscription_id }} · {{ item.success ? t('common.success') : item.error }}</li
        >
      </ul>
    </div>
    <template #footer
      ><button
        class="btn btn-primary"
        :disabled="busy || (!pending && (!valid || !confirmed || !!result))"
        @click="submit"
        >{{ pending ? t('common.retry') : t('common.confirm') }}</button
      ></template
    >
  </BaseDialog>
</template>
