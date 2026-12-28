<template>
  <div class="space-y-1">
    <div class="flex flex-wrap items-center gap-1.5">
      <slot name="pre-actions" />

      <button
        v-if="visible"
        type="button"
        data-testid="claude-reset-count"
        class="inline-flex items-center gap-0.5 rounded-compact px-1.5 py-0.5 text-xs font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50 text-gray-600 enabled:hover:bg-surface-hover enabled:hover:text-gray-900 dark:text-dark-300 dark:enabled:hover:text-white"
        :disabled="loading || redeeming"
        :title="countButtonTitle"
        @click="refresh"
      >
        <Icon name="refresh" size="xs" :class="{ 'animate-spin': loading }" :stroke-width="2" />
        {{ t('claudeResetCredits.count')
        }}<span v-if="status" class="ml-0.5 tabular-nums">{{ totalResets }}</span>
      </button>

      <button
        v-if="visible"
        type="button"
        data-testid="claude-reset-redeem"
        class="inline-flex items-center gap-0.5 rounded-compact px-1.5 py-0.5 text-xs font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50 text-orange-600 enabled:hover:bg-surface-hover dark:text-orange-400"
        :disabled="redeeming || loading || !canRedeem"
        :title="redeemButtonTitle"
        @click="openRedeemConfirm"
      >
        <Icon name="refresh" size="xs" :class="{ 'animate-spin': redeeming }" :stroke-width="2" />
        {{ t('claudeResetCredits.reset') }}
      </button>
    </div>

    <div
      v-if="visible && status && (primaryCredit || !status.eligible || cooldownActive)"
      class="flex flex-wrap items-center gap-1"
    >
      <span
        v-if="primaryCredit?.expires_at"
        data-testid="claude-reset-expiry"
        class="inline-flex max-w-full items-center rounded-compact bg-surface-badge px-1.5 py-0.5 text-xs leading-4 text-gray-600 tabular-nums dark:text-gray-300"
        :title="creditTitle"
      >
        {{
          t('claudeResetCredits.expiresAt', { time: formatTime(primaryCredit.expires_at, 'short') })
        }}
      </span>
      <span
        v-if="status.eligible && totalResets > 0 && status.available_count === 0"
        data-testid="claude-reset-not-usable"
        class="text-xs text-gray-500 dark:text-gray-400"
      >
        {{ t('claudeResetCredits.notUsableNow') }}
      </span>
      <span v-if="!status.eligible" class="text-xs text-amber-600 dark:text-amber-400">
        {{ t('claudeResetCredits.ineligible') }}
      </span>
      <span
        v-if="cooldownActive"
        data-testid="claude-reset-cooldown"
        class="text-xs text-amber-600 dark:text-amber-400"
      >
        {{
          t('claudeResetCredits.cooldown', { time: formatTime(status.cooldown_until!, 'short') })
        }}
      </span>
    </div>

    <div v-if="visible && error" role="alert" class="text-xs text-red-600 dark:text-red-400">
      {{ t('claudeResetCredits.error') }}
    </div>
    <div
      v-if="visible && redeemFeedback"
      data-testid="claude-reset-feedback"
      :role="redeemFeedback.kind === 'success' ? 'status' : 'alert'"
      class="text-xs"
      :class="feedbackClass"
      :title="redeemFeedback.text"
    >
      {{ redeemFeedback.text }}
    </div>

    <ConfirmDialog
      v-if="visible"
      :show="showRedeemConfirm"
      :title="t('claudeResetCredits.confirmTitle')"
      :message="confirmMessage"
      :confirm-text="t('claudeResetCredits.reset')"
      :cancel-text="t('common.cancel')"
      danger
      @confirm="confirmRedeem"
      @cancel="showRedeemConfirm = false"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Provider } from '@/api/admin/providers.types'
import {
  getClaudeResetCredits,
  redeemClaudeResetCredit,
  type ClaudeResetCredits,
  type ClaudeResetOutcome,
} from '@/api/pikewayClaudeReset'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/icons/Icon.vue'

// ClaudeResetCreditsCell.vue is a Pikeway addition: it shows how many usage-limit resets a Claude
// OAuth provider holds and lets an administrator use one. Reading the count never uses a reset;
// only the confirmed reset button does. The parent's own buttons share the row through #pre-actions,
// which always renders.

const props = defineProps<{ provider: Provider }>()
// Fired after a redemption attempt so the parent can refresh the usage row.
const emit = defineEmits<{ redeemed: [outcome: ClaudeResetOutcome] }>()
const { t } = useI18n()
const status = ref<ClaudeResetCredits | null>(null)
const loading = ref(false)
const error = ref(false)
const redeeming = ref(false)
const showRedeemConfirm = ref(false)
const redeemFeedback = ref<{ kind: 'success' | 'warning' | 'error'; text: string } | null>(null)
// One key per operator confirmation. It survives a failed request so retrying the
// same confirmation replays server-side instead of claiming a second reset.
let pendingKey: string | null = null
let generation = 0

const visible = computed(
  () => props.provider.platform === 'anthropic' && props.provider.type === 'oauth',
)

watch(
  () => [props.provider.id, props.provider.platform, props.provider.type],
  () => {
    generation++
    status.value = null
    loading.value = false
    error.value = false
    redeeming.value = false
    showRedeemConfirm.value = false
    redeemFeedback.value = null
    pendingKey = null
  },
)

// Same expiry format as OpenAIQuotaResetCell.
const formatTime = (value: string, style: 'short' | 'full'): string => {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  const options: Intl.DateTimeFormatOptions = {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  }
  if (style === 'full') options.year = 'numeric'
  return new Intl.DateTimeFormat(undefined, options).format(date)
}

// The number held, not the number usable at this moment.
const totalResets = computed(() =>
  (status.value?.credits ?? []).reduce((sum, c) => sum + c.resets_left, 0),
)

// The credit used next, otherwise the one that expires first.
const primaryCredit = computed(() => {
  const credits = status.value?.credits ?? []
  return (
    credits.find((c) => c.redeemable) ??
    [...credits].sort((a, b) => expiryMs(a.expires_at) - expiryMs(b.expires_at))[0] ??
    null
  )
})

// Missing or unreadable expiry times sort last.
function expiryMs(value?: string): number {
  const ms = value ? new Date(value).getTime() : NaN
  return Number.isNaN(ms) ? Number.POSITIVE_INFINITY : ms
}

// The page may stay open past the cooldown, so compare with the current time.
const cooldownActive = computed(() => {
  const until = status.value?.cooldown_until
  return !!until && new Date(until).getTime() > Date.now()
})

const creditTitle = computed(() => {
  const credit = primaryCredit.value
  if (!credit) return ''
  const lines = [credit.label]
  if (credit.expires_at)
    lines.push(
      t('claudeResetCredits.expiresAtFull', { time: formatTime(credit.expires_at, 'full') }),
    )
  if (credit.clears.length)
    lines.push(t('claudeResetCredits.clears', { windows: windowLabels(credit.clears) }))
  if (credit.use_requires_limit) lines.push(t('claudeResetCredits.requiresLimit'))
  return lines.join('\n')
})

// Windows we do not know keep their upstream name.
const windowKeys: Record<string, string> = {
  five_hour: 'fiveHour',
  seven_day: 'sevenDay',
  seven_day_overage_included: 'sevenDayOverage',
}
function windowLabels(windows?: string[]): string {
  return (windows ?? [])
    .map((w) => (windowKeys[w] ? t(`claudeResetCredits.windows.${windowKeys[w]}`) : w))
    .join(', ')
}

const countButtonTitle = computed(() => {
  if (!status.value) return t('claudeResetCredits.countTooltipLoad')
  return [
    t('claudeResetCredits.countTooltipRefresh'),
    t('claudeResetCredits.fetched', { time: formatTime(status.value.fetched_at, 'full') }),
  ].join('\n')
})

const canRedeem = computed(() => (status.value?.available_count ?? 0) > 0)

const redeemButtonTitle = computed(() => {
  if (!status.value) return t('claudeResetCredits.resetTooltipNeedQuery')
  if (!canRedeem.value) return t('claudeResetCredits.resetTooltipNone')
  return t('claudeResetCredits.resetTooltipReady')
})

const confirmMessage = computed(() => {
  const next = status.value?.credits.find((c) => c.redeemable)
  return t('claudeResetCredits.confirmMessage', {
    windows: windowLabels(next?.clears) || '—',
    count: Math.max(totalResets.value - 1, 0),
  })
})

const feedbackClass = computed(() => {
  switch (redeemFeedback.value?.kind) {
    case 'success':
      return 'text-emerald-600 dark:text-emerald-400'
    case 'warning':
      return 'text-amber-600 dark:text-amber-400'
    default:
      return 'text-red-600 dark:text-red-400'
  }
})

function newOperationKey(providerID: number): string {
  const id =
    globalThis.crypto?.randomUUID?.() ?? `${Date.now()}-${Math.random().toString(36).slice(2)}`
  return `claude-reset-${providerID}-${id}`
}

function openRedeemConfirm() {
  if (redeeming.value || loading.value || !canRedeem.value) return
  showRedeemConfirm.value = true
}

function outcomeFeedback(result: ClaudeResetOutcome): {
  kind: 'success' | 'warning' | 'error'
  text: string
} {
  const key = 'claudeResetCredits.outcome'
  switch (result.outcome) {
    case 'reset':
      return {
        kind: 'success',
        text: t(`${key}.reset`, { windows: windowLabels(result.cleared) || '—' }),
      }
    case 'already_used':
      return { kind: 'warning', text: t(`${key}.alreadyUsed`) }
    case 'cooldown':
      return {
        kind: 'warning',
        text: result.cooldown_until
          ? t(`${key}.cooldownUntil`, { time: formatTime(result.cooldown_until, 'short') })
          : t(`${key}.cooldown`),
      }
    case 'not_limited':
      return { kind: 'warning', text: t(`${key}.notLimited`) }
    case 'ineligible':
      return { kind: 'error', text: t(`${key}.ineligible`) }
    default:
      if (result.reason === 'upstream_unavailable')
        return { kind: 'warning', text: t(`${key}.unavailable`) }
      return { kind: 'warning', text: t(`${key}.unknown`) }
  }
}

// Refusals issued before any claim was sent: the next attempt is a new confirmation.
const preClaimRefusals = new Set([
  'CLAUDE_RESET_BUSY',
  'CLAUDE_RESET_NOT_AVAILABLE',
  'CLAUDE_RESET_UNRESOLVED',
  'CLAUDE_RESET_UPSTREAM_UNAVAILABLE',
])

function errorText(e: unknown): string {
  const err = e as { reason?: string; message?: string }
  switch (err?.reason) {
    case 'CLAUDE_RESET_UNRESOLVED':
      return t('claudeResetCredits.outcome.unknown')
    case 'CLAUDE_RESET_BUSY':
      return t('claudeResetCredits.outcome.busy')
    case 'CLAUDE_RESET_NOT_AVAILABLE':
      return t('claudeResetCredits.outcome.notAvailable')
    case 'CLAUDE_RESET_UPSTREAM_UNAVAILABLE':
      return t('claudeResetCredits.outcome.unavailable')
    case 'IDEMPOTENCY_IN_PROGRESS':
      return t('claudeResetCredits.outcome.inProgress')
    case 'IDEMPOTENCY_RETRY_BACKOFF':
      return t('claudeResetCredits.outcome.retryBackoff')
    default:
      return err?.message || t('claudeResetCredits.outcome.failed')
  }
}

async function confirmRedeem() {
  showRedeemConfirm.value = false
  if (redeeming.value || loading.value || !canRedeem.value) return
  const providerID = props.provider.id
  const current = generation
  pendingKey ??= newOperationKey(providerID)
  redeeming.value = true
  redeemFeedback.value = null
  try {
    const result = await redeemClaudeResetCredit(providerID, pendingKey)
    if (current !== generation) return
    // A definite server answer ends this confirmation; the next one gets a new key.
    pendingKey = null
    redeemFeedback.value = outcomeFeedback(result)
    redeeming.value = false
    emit('redeemed', result)
    await refresh()
  } catch (e) {
    if (current !== generation) return
    // Transport or unknown errors keep the key so a retry replays server-side.
    if (preClaimRefusals.has((e as { reason?: string })?.reason ?? '')) pendingKey = null
    redeemFeedback.value = { kind: 'error', text: errorText(e) }
  } finally {
    if (current === generation) redeeming.value = false
  }
}

async function refresh() {
  if (loading.value || redeeming.value) return
  const current = ++generation
  loading.value = true
  error.value = false
  try {
    const result = await getClaudeResetCredits(props.provider.id)
    if (current === generation) status.value = result
  } catch {
    if (current === generation) {
      error.value = true
      status.value = null
    }
  } finally {
    if (current === generation) loading.value = false
  }
}
</script>
