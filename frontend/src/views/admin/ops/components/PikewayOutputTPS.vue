<script setup lang="ts">
// PikewayOutputTPS.vue displays exact raw-request percentiles without confusing missing measurements with zero.
import { useI18n } from 'vue-i18n'
import type { PikewayOutputTPS } from '@/api/admin/pikewayObservations'
import en from '@/i18n/locales/en/admin/pikewayObservations'
import zh from '@/i18n/locales/zh/admin/pikewayObservations'

defineProps<{ value?: PikewayOutputTPS | null }>()
const { t } = useI18n({ useScope: 'local', messages: { en, zh } })
const speed = (value: number | null | undefined) =>
  typeof value === 'number' && Number.isFinite(value) ? value.toFixed(1) : '—'
</script>

<template>
  <section
    class="mt-3 rounded-surface border border-gray-200 p-3 dark:border-dark-700"
    :title="t('outputHint')"
  >
    <h3 class="text-sm font-medium text-gray-900 dark:text-white">{{ t('output') }}</h3>
    <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('outputHint') }}</p>
    <table class="mt-2 w-full text-left text-sm tabular-nums">
      <thead
        ><tr
          ><th scope="col">P5</th><th scope="col">P10</th><th scope="col">P50</th
          ><th scope="col">{{ t('samples') }}</th></tr
        ></thead
      >
      <tbody
        ><tr
          ><td>{{ speed(value?.p5) }}</td
          ><td>{{ speed(value?.p10) }}</td
          ><td>{{ speed(value?.p50) }}</td
          ><td>{{ value?.samples == null ? '—' : value.samples.toLocaleString() }}</td></tr
        ></tbody
      >
    </table>
    <p v-if="value?.status !== 'observed'" class="mt-1 text-xs text-gray-500" role="status">{{
      t('unknown')
    }}</p>
  </section>
</template>
