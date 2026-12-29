<template>
  <div data-testid="platform-quota">
    <SettingToggleRow
      id="pikeway-platform-quota"
      v-model="open"
      :label="t('platformQuota.title')"
      :hint="failed ? t('platformQuota.loadFailed') : t('platformQuota.hint')"
      :help="t('platformQuota.help')"
      :disabled="!ready"
    />
    <Collapse :open="open" unmount-on-hide>
      <div class="mt-3 space-y-3">
        <div v-for="row in rows" :key="row.platform" class="space-y-1">
          <p class="text-sm font-medium text-gray-900 dark:text-white">
            {{ platformLabel(row.platform) }}
          </p>
          <div class="grid grid-cols-3 gap-2">
            <div v-for="window in windows" :key="window">
              <input
                v-model="row[window]"
                type="number"
                min="0"
                step="any"
                class="input"
                :aria-label="`${platformLabel(row.platform)} ${t(`platformQuota.${window}`)}`"
                :placeholder="t(`platformQuota.${window}`)"
                :data-testid="`platform-quota-${row.platform}-${window}`"
              />
              <p class="input-hint">
                {{ t('platformQuota.used', { amount: row.used[window].toFixed(2) }) }}
              </p>
            </div>
          </div>
        </div>
      </div>
    </Collapse>
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  getPlatformQuotas,
  setPlatformQuotas,
  type PlatformQuota,
} from '@/api/pikewayPlatformQuota'
import Collapse from '@/components/common/Collapse.vue'
import SettingToggleRow from '@/components/common/settings/SettingToggleRow.vue'
import { extractApiErrorMessage } from '@/utils/apiError'
import { platformLabel } from '@/utils/platformColors'

// PlatformQuotaFields.vue is a Pikeway addition: the platform limits in the user form. Switching
// them off removes all limits. The form saves them after the user itself.

const props = defineProps<{ userId: number }>()
const { t } = useI18n()
const windows = ['daily', 'weekly', 'monthly'] as const
type Window = (typeof windows)[number]
type Row = Record<Window, number | string> & { platform: string; used: Record<Window, number> }

const rows = ref<Row[]>([])
const open = ref(false)
const ready = ref(false) // false until the stored limits are known, so they are never overwritten blindly
const failed = ref(false)
let stored = ''

const limit = (value: number | string) => (String(value).trim() === '' ? null : Number(value))

function quotas(): Record<string, PlatformQuota> {
  const out: Record<string, PlatformQuota> = {}
  if (!open.value) return out
  for (const row of rows.value) {
    const quota = {
      daily_limit_usd: limit(row.daily),
      weekly_limit_usd: limit(row.weekly),
      monthly_limit_usd: limit(row.monthly),
    }
    if (Object.values(quota).some((value) => value !== null)) out[row.platform] = quota
  }
  return out
}

watch(
  () => props.userId,
  async (id) => {
    ready.value = failed.value = open.value = false
    rows.value = []
    try {
      const loaded = await getPlatformQuotas(id)
      if (id !== props.userId) return
      rows.value = loaded.map((row) => ({
        platform: row.platform,
        daily: row.daily_limit_usd ?? '',
        weekly: row.weekly_limit_usd ?? '',
        monthly: row.monthly_limit_usd ?? '',
        used: {
          daily: row.daily_usage_usd,
          weekly: row.weekly_usage_usd,
          monthly: row.monthly_usage_usd,
        },
      }))
      open.value = true
      open.value = Object.keys(quotas()).length > 0
      stored = JSON.stringify(quotas())
      ready.value = true
    } catch {
      if (id === props.userId) failed.value = true
    }
  },
  { immediate: true },
)

defineExpose({
  /** save stores changed limits. */
  async save(): Promise<void> {
    const next = quotas()
    if (!ready.value || JSON.stringify(next) === stored) return
    try {
      await setPlatformQuotas(props.userId, next)
    } catch (error) {
      throw Object.assign(
        new Error(
          t('platformQuota.saveFailed', {
            error: extractApiErrorMessage(error, t('common.error')),
          }),
        ),
        { cause: error },
      )
    }
    stored = JSON.stringify(next)
  },
})
</script>
