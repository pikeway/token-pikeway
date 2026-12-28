<template>
  <div
    class="group/priority inline-flex h-7 items-center rounded-control border transition-colors duration-150"
    :class="
      editing || dirty
        ? 'border-primary-300 bg-primary-50/70 dark:border-primary-700 dark:bg-primary-900/20'
        : 'border-transparent hover:bg-surface-hover'
    "
    data-testid="provider-priority-cell"
  >
    <button
      v-for="control in controls"
      :key="control.delta"
      type="button"
      class="flex h-full w-6 items-center justify-center rounded-control text-gray-500 opacity-0 transition hover:text-primary-600 focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 disabled:cursor-not-allowed group-hover/priority:opacity-100 dark:text-gray-400"
      :class="[control.order, (editing || dirty) && '!opacity-100']"
      :disabled="saving || clamp(draft + control.delta) === draft"
      :title="control.label"
      :aria-label="control.label"
      :data-testid="control.testId"
      @click="step(control.delta)"
    >
      <Icon :name="control.icon" size="xs" />
    </button>

    <input
      v-if="editing"
      ref="inputRef"
      v-model="inputValue"
      type="text"
      inputmode="numeric"
      class="order-2 h-full w-10 border-0 bg-transparent p-0 text-center text-sm tabular-nums text-gray-900 focus:outline-none focus:ring-0 dark:text-white"
      :aria-label="t('admin.providers.priority')"
      data-testid="provider-priority-input"
      @keydown.enter.prevent="commitInput"
      @keydown.esc.stop.prevent="cancelInput"
      @keydown.up.prevent="nudgeInput(1)"
      @keydown.down.prevent="nudgeInput(-1)"
      @blur="commitInput"
    />
    <button
      v-else
      type="button"
      class="order-2 flex h-full min-w-8 items-center justify-center rounded-control px-1 text-sm tabular-nums transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500"
      :class="
        dirty
          ? 'font-semibold text-primary-600 dark:text-primary-400'
          : 'text-gray-700 hover:text-gray-900 dark:text-gray-300 dark:hover:text-white'
      "
      :disabled="saving"
      :aria-busy="saving"
      :title="t('admin.providers.priorityQuick.editHint')"
      data-testid="provider-priority-value"
      @click="startEditing"
    >
      {{ draft }}
    </button>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores/app'
import type { Provider } from '@/api/admin/providers.types'
import { extractApiErrorMessage } from '@/utils/apiError'

// ProviderPriorityCell.vue changes a provider's priority from the list: step buttons appear
// on hover or focus, and a click on the value lets the administrator type one. Quick steps
// are saved as one priority-only update, and a failed save restores the stored value.

const MIN_PRIORITY = 1
const MAX_PRIORITY = 9999
const SAVE_DEBOUNCE_MS = 450 // merges consecutive steps into one request

const props = defineProps<{
  provider: Provider // displayed provider row
}>()
const emit = defineEmits<{
  (e: 'updated', provider: Provider): void // saved provider returned by the server
}>()

const { t } = useI18n()
const appStore = useAppStore()

// draft is the shown value; it differs from the row while a change waits to be saved.
const draft = ref(props.provider.priority)
const saving = ref(false)
const editing = ref(false)
const inputValue = ref('')
const inputRef = ref<HTMLInputElement | null>(null)
let saveTimer: ReturnType<typeof setTimeout> | null = null

const dirty = computed(() => draft.value !== props.provider.priority)

// controls describes both step buttons; a smaller number means the provider is used first.
const controls = computed(
  () =>
    [
      {
        delta: -1,
        icon: 'minus',
        order: 'order-1',
        label: t('admin.providers.priorityQuick.raise'),
        testId: 'provider-priority-decrement',
      },
      {
        delta: 1,
        icon: 'plus',
        order: 'order-3',
        label: t('admin.providers.priorityQuick.lower'),
        testId: 'provider-priority-increment',
      },
    ] as const,
)

// List refreshes update the shown value unless the administrator is changing it.
watch(
  () => props.provider.priority,
  (next) => {
    if (!saving.value && !saveTimer && !editing.value) draft.value = next
  },
)

// clamp keeps values inside the supported range.
function clamp(value: number): number {
  return Math.min(MAX_PRIORITY, Math.max(MIN_PRIORITY, value))
}

// clearSaveTimer cancels a scheduled save.
function clearSaveTimer(): void {
  if (saveTimer) clearTimeout(saveTimer)
  saveTimer = null
}

// save sends the draft when it differs from the stored priority.
async function save(): Promise<void> {
  clearSaveTimer()
  if (!dirty.value) return
  saving.value = true
  try {
    emit('updated', await adminAPI.providers.update(props.provider.id, { priority: draft.value }))
  } catch (error) {
    draft.value = props.provider.priority
    appStore.showError(extractApiErrorMessage(error, t('admin.providers.priorityQuick.failed')))
  } finally {
    saving.value = false
  }
}

// step changes the draft and schedules one save after the last click.
function step(delta: number): void {
  if (saving.value) return
  draft.value = clamp(draft.value + delta)
  clearSaveTimer()
  saveTimer = setTimeout(() => void save(), SAVE_DEBOUNCE_MS)
}

// startEditing opens the number input with the current draft selected.
async function startEditing(): Promise<void> {
  clearSaveTimer()
  inputValue.value = String(draft.value)
  editing.value = true
  await nextTick()
  inputRef.value?.focus()
  inputRef.value?.select()
}

// nudgeInput applies arrow keys to the typed value.
function nudgeInput(delta: number): void {
  const current = Number.parseInt(inputValue.value, 10)
  inputValue.value = String(clamp((Number.isNaN(current) ? draft.value : current) + delta))
}

// commitInput saves a typed number and keeps the former value for other text.
function commitInput(): void {
  if (!editing.value) return
  editing.value = false
  const typed = Number.parseInt(inputValue.value, 10)
  if (!Number.isNaN(typed)) draft.value = clamp(typed)
  void save()
}

// cancelInput closes the input and returns to the stored priority.
function cancelInput(): void {
  editing.value = false
  draft.value = props.provider.priority
}

// A pending step is saved before the row disappears, for example on a page change.
onBeforeUnmount(() => {
  if (saveTimer) void save()
})
</script>
