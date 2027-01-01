<template>
  <AppLayout>
    <TablePageLayout>
      <template #filters>
        <div class="space-y-3">
          <p v-if="notice" class="flex flex-wrap items-center gap-2 text-sm" role="status">
            <Icon name="exclamationTriangle" size="sm" class="text-amber-500" />
            <span class="text-gray-700 dark:text-gray-300">{{ notice }}</span>
          </p>
          <form class="flex flex-wrap items-center gap-2" @submit.prevent="reload">
            <div class="input-icon-wrap min-w-0 flex-1 sm:w-64 sm:flex-none">
              <Icon name="search" size="md" class="input-icon text-gray-400" />
              <input
                v-model.trim="query"
                type="search"
                class="input input-has-icon"
                :placeholder="t('conversations.search')"
                :aria-label="t('conversations.search')"
              />
            </div>
            <input
              v-model="from"
              type="date"
              class="input w-auto"
              :title="t('conversations.from')"
              :aria-label="t('conversations.from')"
              @change="reload"
            />
            <input
              v-model="to"
              type="date"
              class="input w-auto"
              :title="t('conversations.to')"
              :aria-label="t('conversations.to')"
              @change="reload"
            />
            <label class="flex items-center gap-2 text-sm text-gray-600 dark:text-gray-300">
              <Toggle
                v-model="latestOnly"
                size="sm"
                :disabled="!!conversation || !!query"
                :aria-label="t('conversations.latestOnly')"
                @update:model-value="reload"
              />
              {{ t('conversations.latestOnly') }}
            </label>
            <div class="ml-auto flex items-center gap-2">
              <button
                type="submit"
                class="btn btn-secondary btn-icon"
                :disabled="loading"
                :title="t('common.refresh')"
                :aria-label="t('common.refresh')"
              >
                <Icon name="refresh" size="sm" :class="loading ? 'animate-spin' : ''" />
              </button>
              <button
                type="button"
                class="btn btn-secondary"
                :disabled="!status"
                @click="settingsOpen = true"
              >
                <Icon name="cog" size="sm" class="mr-1.5" />
                {{ t('conversations.settings') }}
              </button>
            </div>
          </form>
          <div v-if="activeFilters.length" class="flex flex-wrap gap-2">
            <button
              v-for="f in activeFilters"
              :key="f.label"
              type="button"
              class="badge badge-primary gap-1"
              @click="removeFilter(f.clear)"
            >
              {{ f.label }}
              <Icon name="x" size="xs" />
            </button>
          </div>
        </div>
      </template>

      <template #table>
        <DataTable :columns="columns" :data="rows" :loading="loading" row-key="id">
          <template #cell-created_at="{ value }">
            <span class="whitespace-nowrap text-gray-600 dark:text-gray-300">{{
              formatTime(value)
            }}</span>
          </template>
          <template #cell-user="{ row }">
            <button
              type="button"
              class="text-left text-primary-600 hover:underline dark:text-primary-400"
              @click="filterUser(row)"
              >{{ userName(row) }}</button
            >
            <p class="text-xs text-gray-400">{{ row.api_key_name }}</p>
          </template>
          <template #cell-provider="{ row }">
            <button
              v-if="row.provider_id"
              type="button"
              class="text-left text-primary-600 hover:underline dark:text-primary-400"
              @click="filterProvider(row)"
              >{{ providerName(row) }}</button
            >
            <span v-else>—</span>
          </template>
          <template #cell-content="{ row }">
            <div class="min-w-64 max-w-md">
              <p class="line-clamp-2 whitespace-normal break-words">{{
                row.preview || t('conversations.noText')
              }}</p>
              <button
                v-if="row.conversation && !conversation"
                type="button"
                class="text-xs text-gray-400 hover:underline"
                :title="t('conversations.wholeConversation')"
                @click="filterConversation(row)"
                >{{ t('conversations.messages', { n: row.message_count }) }}</button
              >
            </div>
          </template>
          <template #cell-client="{ row }">
            <div class="max-w-48 text-xs">
              <p class="truncate" :title="row.user_agent">{{ row.user_agent }}</p>
              <p class="text-gray-400">{{ row.ip }}</p>
            </div>
          </template>
          <template #cell-status="{ value }">
            <!-- A WebSocket turn is recorded before its reply and has no status. -->
            <span
              v-if="value"
              :class="['badge', value >= 400 ? 'badge-danger' : 'badge-success']"
              >{{ value }}</span
            >
            <span v-else>—</span>
          </template>
          <template #cell-actions="{ row }">
            <button
              type="button"
              class="text-primary-600 hover:underline dark:text-primary-400"
              @click="open(row.id)"
              >{{ t('conversations.view') }}</button
            >
          </template>
          <template #empty>
            <EmptyState compact icon-name="chat" :title="t('conversations.empty')" />
          </template>
        </DataTable>
      </template>

      <template #pagination>
        <div v-if="hasMore" class="p-3 text-center">
          <button type="button" class="btn btn-secondary" :disabled="loading" @click="load(true)">{{
            t('conversations.more')
          }}</button>
        </div>
      </template>
    </TablePageLayout>

    <ConversationSettingsDialog
      :show="settingsOpen"
      :status="status"
      @close="settingsOpen = false"
      @saved="settingsSaved"
    />

    <BaseDialog
      :show="!!detail"
      :title="t('conversations.detail')"
      width="extra-wide"
      close-on-click-outside
      @close="detail = null"
    >
      <div v-if="detail" :key="detail.id" class="space-y-4 py-2">
        <p class="break-words text-xs text-gray-500 dark:text-gray-400">{{
          [
            formatTime(detail.created_at),
            userName(detail),
            providerName(detail),
            detail.model,
            detail.ip,
            detail.user_agent,
          ]
            .filter(Boolean)
            .join(' · ')
        }}</p>
        <Disclosure v-if="detail.request_headers" summary-class="text-sm">
          <template #summary>{{ t('conversations.requestHeaders') }}</template>
          <pre
            class="mt-2 max-h-96 overflow-auto whitespace-pre-wrap break-all rounded-control bg-surface-subtle p-3 font-mono text-xs"
            >{{ JSON.stringify(detail.request_headers, null, 2) }}</pre>
        </Disclosure>
        <PikewayOutboundAttempts :attempts="detail.outbound_attempts" />
        <Disclosure v-if="system" summary-class="text-sm">
          <template #summary>{{ t('conversations.system') }}</template>
          <ConversationParts class="mt-2" :parts="[{ kind: 'text', text: system }]" />
        </Disclosure>
        <button
          v-if="hidden > 0"
          type="button"
          class="btn btn-secondary btn-sm"
          @click="showHistory = true"
          >{{ t('conversations.history', { n: hidden }) }}</button
        >
        <section
          v-for="(m, i) in shownMessages"
          :key="hidden + i"
          class="rounded-surface border border-black/8 p-4 dark:border-dark-600"
        >
          <h4
            class="mb-2 text-xs font-semibold"
            :class="
              m.role === 'user'
                ? 'text-primary-600 dark:text-primary-400'
                : 'text-emerald-600 dark:text-emerald-400'
            "
            >{{ m.role }}</h4
          >
          <ConversationParts :parts="m.parts" />
        </section>
        <section class="rounded-surface border border-emerald-500/40 p-4">
          <h4 class="mb-2 text-xs font-semibold text-emerald-600 dark:text-emerald-400">{{
            t('conversations.reply')
          }}</h4>
          <ConversationParts v-if="reply.length" :parts="reply" />
          <p v-else class="text-sm text-gray-500 dark:text-gray-400">{{
            t('conversations.noReply')
          }}</p>
        </section>
      </div>
      <template #footer>
        <button type="button" class="btn btn-secondary" @click="download">{{
          t('conversations.download')
        }}</button>
      </template>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  getConversation,
  getConversationSettings,
  listConversations,
  type ConversationDetail,
  type ConversationRow,
  type ConversationStatus,
} from '@/api/pikewayConversations'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Disclosure from '@/components/common/Disclosure.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import DataTable from '@/components/common/table/DataTable.vue'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import ConversationParts from '@/components/pikeway/ConversationParts.vue'
import ConversationSettingsDialog from '@/components/pikeway/ConversationSettingsDialog.vue'
import PikewayOutboundAttempts from '@/components/pikeway/PikewayOutboundAttempts.vue'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'
import { replyParts, requestMessages, systemText } from '@/utils/pikewayConversationView'

// PikewayConversationsView.vue is a Pikeway addition: administrators search what users
// sent and what the model answered, and switch the recording on or off.

const PAGE = 50
const TAIL = 20 // Long agent sessions open at the end; the rest is one click away.
const { t, locale } = useI18n()
const appStore = useAppStore()

const query = ref('')
const from = ref('')
const to = ref('')
const latestOnly = ref(true)
const user = ref<{ id: number; name: string } | null>(null)
const provider = ref<{ id: number; name: string } | null>(null)
const conversation = ref('')

const rows = ref<ConversationRow[]>([])
const hasMore = ref(false)
const loading = ref(false)
const detail = shallowRef<ConversationDetail | null>(null)
const showHistory = ref(false)
const status = ref<ConversationStatus | null>(null)
const settingsOpen = ref(false)
let requestNo = 0

const columns = computed(() => [
  { key: 'created_at', label: t('conversations.time') },
  { key: 'user', label: t('conversations.user') },
  { key: 'provider', label: t('conversations.provider') },
  { key: 'model', label: t('conversations.model') },
  { key: 'content', label: t('conversations.content') },
  { key: 'client', label: t('conversations.client') },
  { key: 'status', label: t('conversations.status') },
  { key: 'actions', label: '' },
])

const notice = computed(() => {
  if (!status.value) return ''
  if (!status.value.enabled) return t('conversations.off')
  return status.value.full ? t('conversations.full') : ''
})

const userName = (r: ConversationRow) => r.user_email || `#${r.user_id}`
const providerName = (r: ConversationRow) =>
  r.provider_name || (r.provider_id ? `#${r.provider_id}` : '')

const activeFilters = computed(() => {
  const out: { label: string; clear: () => void }[] = []
  if (user.value) {
    const { name } = user.value
    out.push({ label: t('conversations.filterUser', { name }), clear: () => (user.value = null) })
  }
  if (provider.value) {
    const { name } = provider.value
    out.push({
      label: t('conversations.filterProvider', { name }),
      clear: () => (provider.value = null),
    })
  }
  if (conversation.value) {
    out.push({
      label: t('conversations.filterConversation'),
      clear: () => (conversation.value = ''),
    })
  }
  return out
})

function removeFilter(clear: () => void) {
  clear()
  reload()
}

function filterUser(r: ConversationRow) {
  user.value = { id: r.user_id, name: userName(r) }
  reload()
}

function filterProvider(r: ConversationRow) {
  provider.value = { id: r.provider_id, name: providerName(r) }
  reload()
}

function filterConversation(r: ConversationRow) {
  conversation.value = r.conversation
  reload()
}

// day returns local midnight of a yyyy-mm-dd value, plus some days.
function day(value: string, plus = 0): string | undefined {
  if (!value) return undefined
  const [y, m, d] = value.split('-').map(Number)
  return new Date(y, m - 1, d + plus).toISOString()
}

async function load(more = false) {
  const no = ++requestNo // A slower, older answer must not replace a newer one.
  loading.value = true
  try {
    const got = await listConversations({
      q: query.value || undefined,
      user_id: user.value?.id,
      provider_id: provider.value?.id,
      conversation: conversation.value || undefined,
      from: day(from.value),
      to: day(to.value, 1),
      latest: latestOnly.value && !conversation.value && !query.value ? 1 : undefined,
      before_id: more ? rows.value[rows.value.length - 1]?.id : undefined,
      limit: PAGE,
    })
    if (no !== requestNo) return
    rows.value = more ? [...rows.value, ...got] : got
    hasMore.value = got.length === PAGE
  } catch (err: unknown) {
    if (no === requestNo) appStore.showError(extractApiErrorMessage(err, t('common.error')))
  } finally {
    if (no === requestNo) loading.value = false
  }
}
const reload = () => load()

async function loadStatus() {
  try {
    status.value = await getConversationSettings()
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, t('common.error')))
  }
}

async function settingsSaved() {
  settingsOpen.value = false
  await loadStatus()
}

async function open(id: number) {
  try {
    const got = await getConversation(id)
    showHistory.value = false
    detail.value = got
  } catch (err: unknown) {
    appStore.showError(extractApiErrorMessage(err, t('common.error')))
  }
}

const messages = computed(() => (detail.value ? requestMessages(detail.value.request) : []))
const hidden = computed(() => (showHistory.value ? 0 : Math.max(0, messages.value.length - TAIL)))
const shownMessages = computed(() => messages.value.slice(hidden.value))
const system = computed(() => (detail.value ? systemText(detail.value.request) : ''))
const reply = computed(() => (detail.value ? replyParts(detail.value.response) : []))

function download() {
  if (!detail.value) return
  const url = URL.createObjectURL(
    new Blob([JSON.stringify(detail.value, null, 2)], { type: 'application/json' }),
  )
  const a = document.createElement('a')
  a.href = url
  a.download = `conversation-${detail.value.id}.json`
  a.click()
  URL.revokeObjectURL(url)
}

function formatTime(v: string): string {
  return new Date(v).toLocaleString(locale.value, {
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  })
}

onMounted(() => {
  void reload()
  void loadStatus()
})
</script>
