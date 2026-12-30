<script setup lang="ts">
// PikewayProviderErrorHistory.vue loads calendar-day attempt counts independently of usage, including error-only days.
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  getPikewayProviderErrors,
  type PikewayProviderErrors,
} from '@/api/admin/pikewayObservations'
import en from '@/i18n/locales/en/admin/pikewayObservations'
import zh from '@/i18n/locales/zh/admin/pikewayObservations'

const props = defineProps<{ providerId: number | null; show: boolean }>()
const { t } = useI18n({ useScope: 'local', messages: { en, zh } })
const response = ref<PikewayProviderErrors | null>(null)
const loading = ref(false)
let sequence = 0
let controller: AbortController | null = null
const stats = computed(() =>
  props.providerId == null ? null : (response.value?.stats[String(props.providerId)] ?? null),
)
watch(
  () => [props.providerId, props.show] as const,
  async ([id, show]) => {
    const request = ++sequence
    controller?.abort()
    response.value = null
    loading.value = false
    if (!id || !show) return
    controller = new AbortController()
    loading.value = true
    try {
      const result = await getPikewayProviderErrors([id], 30, controller.signal)
      if (request === sequence) response.value = result
    } catch {
      /* Failed query remains unknown. */
    } finally {
      if (request === sequence) loading.value = false
    }
  },
  { immediate: true },
)
onBeforeUnmount(() => {
  ++sequence
  controller?.abort()
})
const count = (value: number | null | undefined) => (value == null ? '—' : value.toLocaleString())
</script>

<template>
  <section class="card mt-4 p-4">
    <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('history') }}</h3>
    <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('failuresHint') }}</p>
    <p class="mt-2 text-sm"
      >{{ t('today') }}: {{ count(stats?.today_failed_attempts) }} · {{ t('total') }}:
      {{ count(stats?.total_failed_attempts) }}</p
    >
    <p
      v-if="loading || response?.status !== 'observed'"
      role="status"
      class="mt-2 text-xs text-gray-500"
      >{{ t('unknown') }}</p
    >
    <div v-if="stats" class="mt-3 max-h-64 overflow-auto">
      <table class="w-full text-left text-xs">
        <caption class="sr-only">{{ t('history') }} ({{ response?.timezone }})</caption>
        <thead
          ><tr
            ><th class="p-2" scope="col">{{ t('date') }} ({{ response?.timezone }})</th
            ><th class="p-2" scope="col">{{ t('failures') }}</th></tr
          ></thead
        >
        <tbody
          ><tr v-for="day in stats.history" :key="day.date"
            ><th scope="row" class="p-2 font-normal">{{ day.date }}</th
            ><td class="p-2 tabular-nums">{{ count(day.failed_attempts) }}</td></tr
          ></tbody
        >
      </table>
    </div>
  </section>
</template>
