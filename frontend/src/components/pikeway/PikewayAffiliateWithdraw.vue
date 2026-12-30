<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { affiliatesAPI } from '@/api/admin/affiliates'
import {
  pikewayLookupAffiliateUsers,
  pikewayWithdrawAffiliate,
  pikewayDefinitiveFailure,
} from '@/api/admin/pikewayEntitlements'
import { useAuthStore } from '@/stores/auth'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { extractApiErrorMessage } from '@/utils/apiError'

// PikewayAffiliateWithdraw.vue records a confirmed external payout and persists
// uncertain commands per administrator so navigation cannot silently create another.
const emit = defineEmits<{ completed: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const show = ref(false)
const userID = ref<number | null>(null)
const amount = ref('')
const available = ref<number | null>(null)
const confirmed = ref(false)
const busy = ref(false)
const error = ref('')
const keyword = ref('')
const users = ref<{ id: number; email: string; username: string }[]>([])
const pending = ref<{ key: string; userID: number; amount: string } | null>(null)

function storageKey() {
  return `pikeway.offline-withdraw.${auth.user?.id ?? 0}`
}
function open() {
  error.value = ''
  try {
    pending.value = JSON.parse(sessionStorage.getItem(storageKey()) || 'null')
  } catch {
    pending.value = null
  }
  if (pending.value) {
    userID.value = pending.value.userID
    amount.value = pending.value.amount
  }
  confirmed.value = false
  show.value = true
}
async function lookup() {
  const query = keyword.value
  try {
    users.value = await pikewayLookupAffiliateUsers(query)
  } catch (e) {
    error.value = extractApiErrorMessage(e)
  }
}
async function selectUser(id: number) {
  userID.value = id
  available.value = null
  error.value = ''
  try {
    const overview = await affiliatesAPI.getUserOverview(id)
    if (userID.value === id) available.value = overview.available_quota
  } catch (e) {
    if (userID.value !== id) return
    if ((e as { reason?: string }).reason === 'USER_NOT_FOUND') available.value = 0
    else error.value = extractApiErrorMessage(e)
  }
}
async function submit() {
  if (
    busy.value ||
    (!pending.value && (!userID.value || !confirmed.value || !/^\d+(\.\d+)?$/.test(amount.value)))
  )
    return
  error.value = ''
  if (!pending.value) {
    const command = { key: crypto.randomUUID(), userID: userID.value!, amount: amount.value }
    try {
      sessionStorage.setItem(storageKey(), JSON.stringify(command))
    } catch {
      error.value = t('pikewayEntitlements.storageRequired')
      return
    }
    pending.value = command
  }
  busy.value = true
  try {
    await pikewayWithdrawAffiliate(pending.value.userID, pending.value.amount, pending.value.key)
    sessionStorage.removeItem(storageKey())
    pending.value = null
    amount.value = ''
    confirmed.value = false
    show.value = false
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
</script>

<template>
  <button class="btn btn-secondary" @click="open">{{ t('pikewayEntitlements.withdraw') }}</button>
  <BaseDialog :show="show" :title="t('pikewayEntitlements.withdraw')" @close="show = false">
    <div class="space-y-4">
      <p>{{ t('pikewayEntitlements.withdrawHelp') }}</p>
      <fieldset :disabled="!!pending || busy" class="space-y-3">
        <label class="block"
          >{{ t('admin.users.searchUsers')
          }}<input v-model="keyword" class="input" @change="lookup"
        /></label>
        <select
          class="input"
          :value="userID ?? ''"
          :aria-label="t('pikewayEntitlements.user')"
          @change="selectUser(Number(($event.target as HTMLSelectElement).value))"
        >
          <option value="" disabled>—</option>
          <option v-for="user in users" :key="user.id" :value="user.id"
            >#{{ user.id }} {{ user.email || user.username }}</option
          >
        </select>
        <p v-if="available !== null">{{ t('pikewayEntitlements.available') }}: {{ available }}</p>
        <label class="block"
          >{{ t('pikewayEntitlements.amount')
          }}<input v-model="amount" class="input" inputmode="decimal"
        /></label>
        <button
          v-if="available !== null"
          class="btn btn-secondary"
          @click="amount = String(available)"
          >{{ t('pikewayEntitlements.all') }}</button
        >
        <label class="block"
          ><input v-model="confirmed" type="checkbox" />
          {{ t('pikewayEntitlements.confirmWithdraw') }}</label
        >
      </fieldset>
      <p v-if="pending"
        >#{{ pending.userID }} · {{ pending.amount }} · {{ t('pikewayEntitlements.retryHelp') }}</p
      >
      <p v-if="error" role="alert" class="text-red-600">{{ error }}</p>
    </div>
    <template #footer
      ><button
        class="btn btn-primary"
        :disabled="busy || (!pending && (!userID || !confirmed || !amount))"
        @click="submit"
        >{{ pending ? t('common.retry') : t('common.confirm') }}</button
      ></template
    >
  </BaseDialog>
</template>
