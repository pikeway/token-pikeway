<template>
  <AppLayout>
    <template #page-heading-actions>
      <div class="flex items-center gap-2">
        <span v-if="refreshedAt" class="text-sm text-gray-500 dark:text-gray-400">{{
          t('poolStatus.refreshedAt', {
            time: refreshedAt.toLocaleTimeString(locale, { hour: '2-digit', minute: '2-digit' }),
          })
        }}</span>
        <button
          type="button"
          class="btn btn-secondary btn-icon"
          :disabled="loading"
          :title="t('common.refresh')"
          :aria-label="t('common.refresh')"
          @click="load()"
        >
          <Icon name="refresh" size="sm" :class="loading ? 'animate-spin' : ''" />
        </button>
      </div>
    </template>
    <div class="space-y-4">
      <div v-if="loading && !refreshedAt" class="card p-6"><ContentSkeleton :rows="4" /></div>
      <div v-else-if="groups.length === 0" class="card p-6"
        ><EmptyState icon-name="server" :title="t('poolStatus.empty')"
      /></div>

      <section v-for="group in groups" :key="group.id" class="card p-6">
        <header class="mb-4 flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between">
          <div class="flex items-center gap-2">
            <ProviderIcon v-if="group.brand" :brand="group.brand" size="16px" hide-fallback />
            <h2 class="text-base font-semibold text-gray-900 dark:text-white">{{ group.name }}</h2>
          </div>
          <p class="text-sm text-gray-500 dark:text-gray-400">{{
            t('poolStatus.summary', group.summary)
          }}</p>
        </header>

        <div class="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
          <div
            v-for="acc in group.accounts"
            :key="acc.number"
            class="rounded-surface border border-black/8 p-4 dark:border-dark-600"
          >
            <div class="mb-3 flex items-center justify-between gap-2">
              <div class="flex items-center gap-2">
                <span class="font-medium text-gray-900 dark:text-white">{{
                  t('poolStatus.account', { n: acc.number })
                }}</span>
                <span class="badge badge-gray">
                  {{ planName(acc) || t(`poolStatus.kind.${acc.kind}`) }}
                </span>
              </div>
              <div class="flex items-center gap-3">
                <span
                  class="inline-flex items-center gap-1.5 text-sm"
                  :class="stateText(acc.state)"
                >
                  <span class="h-2 w-2 rounded-full" :class="stateDot(acc.state)"></span>
                  {{ t(`poolStatus.state.${acc.state}`) }}
                </span>
                <span
                  v-if="group.can_switch"
                  :title="locked(acc) ? t('poolStatus.userSwitch.shared') : undefined"
                >
                  <Toggle
                    size="sm"
                    :model-value="!acc.user_off"
                    :disabled="locked(acc) || switching !== null"
                    :aria-label="t('poolStatus.userSwitch.label', { n: acc.number })"
                    @update:model-value="requestSwitch(group, acc, $event)"
                  />
                </span>
              </div>
            </div>

            <p v-if="locked(acc)" class="mb-3 text-xs text-gray-500 dark:text-gray-400">{{
              t('poolStatus.userSwitch.shared')
            }}</p>

            <p
              v-if="acc.state === 'cooling' || acc.reason"
              class="mb-3 text-xs text-gray-500 dark:text-gray-400"
            >
              <template v-if="acc.reason">{{ t(`poolStatus.reason.${acc.reason}`) }}</template>
              <template v-if="acc.until">
                · {{ t('poolStatus.until', { time: formatDateTime(acc.until) }) }}</template
              >
            </p>

            <div v-if="acc.windows.length" class="space-y-2">
              <div v-for="w in acc.windows" :key="`${w.scope ?? ''}:${w.name}`">
                <div class="mb-1 flex justify-between text-xs text-gray-500 dark:text-gray-400">
                  <span :title="w.scope_name"
                    >{{ windowName(w) }} · {{ Math.round(w.used_percent) }}%</span
                  >
                  <span v-if="w.resets_at">{{
                    t('poolStatus.resets', { time: formatDateTime(w.resets_at) })
                  }}</span>
                  <span v-else-if="w.reset">{{ t('poolStatus.windowReset') }}</span>
                </div>
                <div class="h-1.5 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
                  <div
                    class="h-full rounded-full"
                    :class="barColor(w.used_percent)"
                    :style="{ width: `${Math.min(100, Math.max(0, w.used_percent))}%` }"
                  ></div>
                </div>
                <p
                  v-if="w.requests != null && w.tokens != null"
                  class="mt-1 text-xs text-gray-500 dark:text-gray-400"
                >
                  {{
                    t('poolStatus.usage', {
                      requests: formatCompactNumber(w.requests, { allowBillions: false }),
                      tokens: formatCompactNumber(w.tokens),
                    })
                  }}
                </p>
              </div>
            </div>
            <p v-else class="text-xs text-gray-400 dark:text-gray-500">{{
              t('poolStatus.noWindows')
            }}</p>

            <p class="mt-3 text-xs text-gray-500 dark:text-gray-400">
              <template v-if="acc.capacity > 0">{{
                t('poolStatus.load', { inUse: acc.in_use, capacity: acc.capacity })
              }}</template>
              <template v-if="acc.waiting > 0">
                · {{ t('poolStatus.waiting', { n: acc.waiting }) }}</template
              >
            </p>
          </div>
        </div>
      </section>
    </div>

    <ConfirmDialog
      :show="confirming !== null"
      :title="t('poolStatus.userSwitch.lastTitle')"
      :message="t('poolStatus.userSwitch.lastMessage', { n: confirming?.acc.number ?? '' })"
      :confirm-text="t('poolStatus.userSwitch.lastConfirm')"
      danger
      @confirm="confirmSwitch"
      @cancel="confirming = null"
    />
  </AppLayout>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import ContentSkeleton from '@/components/common/ContentSkeleton.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import ProviderIcon from '@/components/common/ProviderIcon.vue'
import {
  getPoolStatus,
  switchPoolAccount,
  type PoolAccount,
  type PoolGroup,
  type PoolState,
  type PoolWindow,
} from '@/api/pikewayPoolStatus'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'
import { formatCompactNumber } from '@/utils/format'
import { planTypeDisplayLabel } from '@/components/provider/form/planType'

// PikewayPoolStatusView.vue is a Pikeway addition: customers see the upstream accounts behind
// their groups, without names, and switch them off or on where the administrator allows it.

const { t, locale } = useI18n()
const appStore = useAppStore()
const groups = ref<PoolGroup[]>([])
const loading = ref(false)
const refreshedAt = ref<Date | null>(null)
let timer: ReturnType<typeof setInterval> | undefined

let latestLoad = 0
// force: load even while another load runs; the older answer is then dropped.
async function load(force = false) {
  if (loading.value && !force) return
  const id = ++latestLoad
  loading.value = true
  try {
    const next = await getPoolStatus()
    if (id !== latestLoad) return
    groups.value = next
    refreshedAt.value = new Date()
  } catch (err: unknown) {
    if (id === latestLoad) appStore.showError(extractApiErrorMessage(err, t('common.error')))
  } finally {
    if (id === latestLoad) loading.value = false
  }
}

// Reset and recovery times always carry the date: a bare "13:00" does not say which day.
function formatDateTime(v: string): string {
  return new Date(v).toLocaleString(locale.value, {
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
}

// 7d_oi is Anthropic's header name for the Fable-only weekly quota.
// Antigravity meters Gemini ("gemini") and Claude/GPT ("3p") models apart.
const scopeNames: Record<string, string> = { gemini: 'Gemini', '3p': 'Claude/GPT' }
function windowName(w: PoolWindow): string {
  if (w.name === '7d_oi') return '7d Fable'
  const scope = w.scope ? (scopeNames[w.scope] ?? w.scope_name ?? w.scope) : w.scope_name
  return scope ? `${w.name} ${scope}` : w.name
}

const switching = ref<string | null>(null)
const confirming = ref<{ group: PoolGroup; acc: PoolAccount } | null>(null)

// A shared account cannot be switched off, but one that is off can come back.
const locked = (acc: PoolAccount) => !!acc.shared && !acc.user_off

function requestSwitch(group: PoolGroup, acc: PoolAccount, enabled: boolean) {
  const serving = (a: PoolAccount) => a.state === 'available' || a.state === 'busy'
  if (!enabled && serving(acc) && !group.accounts.some((a) => a !== acc && serving(a))) {
    confirming.value = { group, acc }
    return
  }
  void applySwitch(group, acc, enabled)
}

function confirmSwitch() {
  const target = confirming.value
  confirming.value = null
  if (target) void applySwitch(target.group, target.acc, false)
}

async function applySwitch(group: PoolGroup, acc: PoolAccount, enabled: boolean) {
  if (!acc.key || switching.value) return
  switching.value = acc.key
  try {
    await switchPoolAccount(group.id, acc.key, enabled)
    appStore.showSuccess(
      t(enabled ? 'poolStatus.userSwitch.on' : 'poolStatus.userSwitch.off', { n: acc.number }),
    )
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, t('common.error')))
  }
  // Also after a failure: the page may have been out of date.
  await load(true)
  switching.value = null
}

function planName(acc: PoolAccount): string {
  if (!acc.plan) return ''
  const known = acc.platform === 'openai' ? planTypeDisplayLabel(acc.plan) : ''
  return known || acc.plan.charAt(0).toUpperCase() + acc.plan.slice(1)
}

const dot: Record<PoolState, string> = {
  available: 'bg-emerald-500',
  busy: 'bg-amber-500',
  cooling: 'bg-sky-500',
  exhausted: 'bg-red-500',
  paused: 'bg-gray-400',
  user_off: 'bg-gray-400',
  unavailable: 'bg-red-500',
}
const text: Record<PoolState, string> = {
  available: 'text-emerald-600 dark:text-emerald-400',
  busy: 'text-amber-600 dark:text-amber-400',
  cooling: 'text-sky-600 dark:text-sky-400',
  exhausted: 'text-red-600 dark:text-red-400',
  paused: 'text-gray-500 dark:text-gray-400',
  user_off: 'text-gray-500 dark:text-gray-400',
  unavailable: 'text-red-600 dark:text-red-400',
}
const stateDot = (s: PoolState) => dot[s] ?? 'bg-gray-400'
const stateText = (s: PoolState) => text[s] ?? 'text-gray-500'
const barColor = (p: number) =>
  p >= 90 ? 'bg-red-500' : p >= 70 ? 'bg-amber-500' : 'bg-emerald-500'

onMounted(() => {
  load()
  // Refresh while the page is open; the endpoint sits behind the panel rate limiter.
  timer = setInterval(() => {
    if (document.visibilityState === 'visible') load()
  }, 60_000)
})
onBeforeUnmount(() => clearInterval(timer))
</script>
