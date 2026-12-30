<script setup lang="ts">
// PikewayGrokDiagnostics.vue refreshes advisory catalogs without publishing form drafts.
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { providersAPI } from '@/api/admin/providers'
import type { Provider } from '@/api/admin/providers.types'
import type { PikewayGrokDiagnostics } from '@/api/admin/pikewayGrokDiagnostics.types'
import type { ModelMappingRow } from '@/utils/modelMappingRules'
import { pikewayGrokMappingStatus } from './pikewayGrokDiagnostics'

const props = defineProps<{
  provider: Provider
  mappings: ModelMappingRow[]
  sourceChanged?: boolean
}>()
const { t } = useI18n()
const diagnostics = ref<PikewayGrokDiagnostics | null>(null)
const loading = ref(false)
const syncing = ref(false)
const failed = ref(false)
const expanded = ref(false)
let generation = 0
let readVersion = 0
let syncController: AbortController | undefined
const label = (key: string) => t(`admin.pikewayGrokDiagnostics.${key}`)
const state = computed(() =>
  props.sourceChanged ? 'source_changed' : (diagnostics.value?.state ?? 'unknown'),
)
const rows = computed(() =>
  props.mappings.map((row) => ({
    ...row,
    status: pikewayGrokMappingStatus(row, diagnostics.value, props.sourceChanged),
  })),
)

async function refresh() {
  const owner = generation
  const version = ++readVersion
  const id = props.provider.id
  loading.value = true
  failed.value = false
  try {
    const result = await providersAPI.getById(id)
    if (owner !== generation || version !== readVersion) return
    diagnostics.value = result.grok_model_diagnostics ?? null
  } catch {
    if (owner === generation && version === readVersion) failed.value = true
  } finally {
    if (owner === generation && version === readVersion) loading.value = false
  }
}

async function sync() {
  if (syncing.value || props.sourceChanged) return
  const owner = generation
  const controller = new AbortController()
  syncController = controller
  syncing.value = true
  failed.value = false
  try {
    await providersAPI.syncUpstreamModels(props.provider.id, controller.signal)
  } catch {
    if (owner === generation) failed.value = true
  } finally {
    if (owner === generation) {
      syncing.value = false
      syncController = undefined
      // Read failures and sync failures have separate ownership. Refresh even
      // after failure because the server may have retained a failed attempt.
      const syncFailed = failed.value
      await refresh()
      if (owner === generation) failed.value ||= syncFailed
    }
  }
}

watch(
  [() => props.provider.id, () => props.provider.platform, () => props.provider.type],
  () => {
    generation++
    syncController?.abort()
    syncing.value = false
    expanded.value = false
    diagnostics.value = props.provider.grok_model_diagnostics ?? null
    void refresh()
  },
  { immediate: true },
)
// Same-account background observations may refresh diagnostics without resetting
// pending synchronization, expanded details, or the parent's editable fields.
watch(
  () => props.provider.grok_model_diagnostics,
  (value) => {
    if (value) diagnostics.value = value
  },
)
onBeforeUnmount(() => {
  generation++
  readVersion++
  syncController?.abort()
})
</script>

<template>
  <section
    class="space-y-3 rounded-surface border border-black/6 p-4 dark:border-dark-700"
    data-testid="grok-catalog-diagnostics"
  >
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h3 class="text-sm font-semibold text-ink">{{ label('title') }}</h3>
      <span class="text-xs text-ink-muted" data-testid="grok-catalog-state">{{
        label(state)
      }}</span>
    </div>
    <p class="input-hint">{{ label('advisory') }}</p>
    <p class="input-hint">{{ label(sourceChanged ? 'saveFirst' : 'draft') }}</p>
    <div class="flex flex-wrap gap-2">
      <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="refresh">{{
        label('refresh')
      }}</button>
      <button
        type="button"
        class="btn btn-secondary btn-sm"
        :disabled="syncing || sourceChanged"
        @click="sync"
        >{{ label(syncing ? 'loading' : 'sync') }}</button
      >
    </div>
    <p v-if="failed" role="status" class="text-xs text-red-600 dark:text-red-400">{{
      label('failed')
    }}</p>
    <ul v-if="rows.length" class="space-y-2">
      <li
        v-for="(row, index) in rows"
        :key="index"
        class="flex flex-wrap items-center justify-between gap-2 text-xs"
      >
        <span class="min-w-0 break-all font-mono">{{ row.from }} → {{ row.to }}</span>
        <span class="text-ink-muted" :data-status="row.status">{{ label(row.status) }}</span>
      </li>
    </ul>
    <button
      type="button"
      class="btn btn-secondary btn-sm"
      :aria-expanded="expanded"
      @click="expanded = !expanded"
    >
      {{ label(state === 'fresh' ? 'details' : 'history') }}
    </button>
    <div
      v-if="expanded"
      class="space-y-2 text-xs text-ink-muted"
      data-testid="grok-catalog-details"
    >
      <p v-if="diagnostics?.fetched_at">{{ label('fetched') }}: {{ diagnostics.fetched_at }}</p>
      <p v-if="diagnostics?.last_attempt"
        >{{ label('attempt') }}: {{ diagnostics.last_attempt.finished_at }} ·
        {{ diagnostics.last_attempt.status }}</p
      >
      <p v-if="!diagnostics?.models.length">{{ label('empty') }}</p>
      <ul v-else class="max-h-menu overflow-auto"
        ><li v-for="model in diagnostics.models" :key="model" class="break-all font-mono">{{
          model
        }}</li></ul
      >
    </div>
  </section>
</template>
