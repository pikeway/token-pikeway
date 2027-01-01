<template>
  <BaseDialog
    :show="show"
    :title="t('pikewayBulk.keysTitle')"
    width="wide"
    :close-on-escape="!busy"
    @close="close"
  >
    <form id="pikeway-key-bulk-form" class="space-y-4" novalidate @submit.prevent="submit">
      <p class="text-sm text-ink-secondary">{{
        t('pikewayBulk.keyHint', { count: pending.length })
      }}</p>
      <fieldset :disabled="busy" class="space-y-4">
        <BulkApplyField
          id="pikeway-bulk-routing"
          v-model="enabled.routing"
          :label="t('keys.groupLabel')"
        >
          <Toggle v-model="composite" :aria-label="t('keys.composite.label')" />
          <p class="input-hint">{{ t('keys.composite.label') }}</p>
          <Select
            v-if="!composite"
            v-model="groupId"
            :options="groupOptions"
            :aria-label="t('keys.groupLabel')"
            searchable
          />
          <RuleListEditor
            v-else
            :items="bindings"
            :min="1"
            :max="20"
            :add-label="t('keys.composite.addMapping')"
            :empty-text="t('keys.composite.mappingRequired')"
            @add="bindings.push({ group_id: null, prefix: '' })"
            @remove="bindings.splice($event, 1)"
          >
            <template #row="{ item }">
              <div class="grid gap-2 sm:grid-cols-2">
                <Select
                  v-model="item.group_id"
                  :options="groupOptions"
                  :aria-label="t('keys.groupLabel')"
                  searchable
                />
                <input
                  v-model="item.prefix"
                  class="input"
                  maxlength="32"
                  :aria-label="t('keys.composite.prefixPlaceholder')"
                  :placeholder="t('keys.composite.prefixPlaceholder')"
                />
              </div>
            </template>
          </RuleListEditor>
        </BulkApplyField>
        <BulkApplyField
          id="pikeway-bulk-billing"
          v-model="enabled.billing"
          :label="t('keys.billing.modeLabel')"
        >
          <Select
            v-model="billingMode"
            :options="billingOptions"
            :aria-label="t('keys.billing.modeLabel')"
          />
          <Select
            v-if="billingMode === 'subscription'"
            v-model="subscriptionId"
            :options="
              subscriptions.map((item) => ({
                value: item.id,
                label: `${item.plan_name} #${item.id}`,
              }))
            "
            :aria-label="t('keys.billing.subscriptionLabel')"
            searchable
          />
        </BulkApplyField>
        <BulkApplyField
          v-for="field in selectFields"
          :id="`pikeway-bulk-${field.key}`"
          :key="field.key"
          v-model="enabled[field.key]"
          :label="t(field.label)"
        >
          <Select
            v-model="values[field.key]"
            :options="field.options"
            :aria-label="t(field.label)"
          />
        </BulkApplyField>
        <BulkApplyField
          v-for="field in limitFields"
          :id="`pikeway-bulk-${field.key}`"
          :key="field.key"
          v-model="enabled[field.key]"
          :label="t(field.label)"
          :hint="t('pikewayBulk.limitHint')"
        >
          <input
            v-model="limits[field.key]"
            type="number"
            min="0"
            :step="field.integer ? 1 : 'any'"
            :max="field.integer ? 2147483647 : undefined"
            class="input"
            :aria-label="t(field.label)"
          />
        </BulkApplyField>
        <BulkApplyField
          v-for="field in booleanFields"
          :id="`pikeway-bulk-${field.key}`"
          :key="field.key"
          v-model="enabled[field.key]"
          :label="t(field.label)"
        >
          <template #control
            ><Toggle v-model="booleans[field.key]" :aria-label="t(field.label)"
          /></template>
        </BulkApplyField>
        <BulkApplyField
          id="pikeway-bulk-expiry"
          v-model="enabled.expires_at"
          :label="t('keys.expiration')"
        >
          <label class="flex items-center gap-2 text-sm"
            ><input v-model="neverExpires" type="checkbox" />{{ t('keys.noExpiration') }}</label
          >
          <DateTimePicker
            v-if="!neverExpires"
            v-model="expiration"
            :aria-label="t('keys.expirationDate')"
          />
        </BulkApplyField>
        <BulkApplyField
          v-for="field in ipFields"
          :id="`pikeway-bulk-${field.key}`"
          :key="field.key"
          v-model="enabled[field.key]"
          :label="t(field.label)"
          :hint="t('pikewayBulk.ipHint')"
        >
          <textarea
            v-model="ipLists[field.key]"
            rows="3"
            class="input font-mono"
            :aria-label="t(field.label)"
          />
        </BulkApplyField>
        <BulkApplyField
          id="pikeway-bulk-models"
          v-model="enabled.model_mapping"
          :label="t('keys.modelRedirect.label')"
        >
          <ModelMappingEditor
            v-model="mappingRows"
            :max="100"
            :title="t('keys.modelRedirect.label')"
            :add-label="t('keys.modelRedirect.addRule')"
            :empty-text="t('keys.modelRedirect.empty')"
            :source-label="t('keys.modelRedirect.source')"
            :target-label="t('keys.modelRedirect.target')"
          />
        </BulkApplyField>
        <label class="flex items-start gap-2 text-sm text-ink-ui"
          ><input v-model="confirmed" type="checkbox" data-test="bulk-confirm" />{{
            t('pikewayBulk.confirmKeys', { count: pending.length })
          }}</label
        >
      </fieldset>
      <p v-if="error" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
      <p v-if="summary" role="status" class="text-sm text-ink">{{ summary }}</p>
      <ul
        v-if="failures.length"
        role="alert"
        class="space-y-2 text-sm text-red-600 dark:text-red-400"
      >
        <li v-for="failure in failures" :key="failure.id" class="break-words"
          >#{{ failure.id }} {{ failure.name }}: {{ failure.message }}</li
        >
      </ul>
    </form>
    <template #footer>
      <button class="btn btn-secondary" :disabled="busy" @click="close">{{
        t('common.close')
      }}</button>
      <button
        class="btn btn-primary"
        form="pikeway-key-bulk-form"
        type="submit"
        :disabled="
          busy || !pending.length || !confirmed || optionsLoading || subscriptionGroupsLoading
        "
        >{{ busy ? t('common.saving') : t('common.save') }}</button
      >
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type {
  ApiKey,
  ApiKeyBillingMode,
  ApiKeyBillingSubscriptionOption,
  UpdateApiKeyRequest,
} from '@/api/keys.types'
import type { Group } from '@/api/groups.types'
import { keysAPI } from '@/api/keys'
import { userGroupsAPI } from '@/api/groups'
import { extractApiErrorMessage } from '@/utils/apiError'
import {
  KEY_REDIRECT_RULES,
  firstModelMappingIssue,
  mappingRowsToRecord,
  validateModelMappingRows,
  type ModelMappingRow,
} from '@/utils/modelMappingRules'
import BaseDialog from '@/components/common/BaseDialog.vue'
import BulkApplyField from '@/components/common/settings/BulkApplyField.vue'
import Select from '@/components/common/Select.vue'
import Toggle from '@/components/common/Toggle.vue'
import RuleListEditor from '@/components/common/RuleListEditor.vue'
import ModelMappingEditor from '@/components/common/ModelMappingEditor.vue'
import DateTimePicker from '@/components/common/DateTimePicker.vue'
import { pikewayUpdateKeys } from './pikewayKeyBulk'

// PikewayBulkEditKeysModal.vue builds opt-in patches and reports each existing key API result without changing ownership or authorization.

const props = defineProps<{ show: boolean; keys: ApiKey[]; scope: 'personal' | 'team' }>()
const emit = defineEmits<{ close: []; completed: [ids: number[]] }>()
const { t } = useI18n()
const enabled = reactive<Record<string, boolean>>({})
const busy = ref(false)
const confirmed = ref(false)
const pending = ref<ApiKey[]>([])
const failures = ref<Array<{ id: number; name: string; message: string }>>([])
const error = ref('')
const summary = ref('')
const optionsLoading = ref(false)
const groups = ref<Group[]>([])
const subscriptionGroups = ref<Group[]>([])
const subscriptionGroupsLoading = ref(false)
const subscriptions = ref<ApiKeyBillingSubscriptionOption[]>([])
const composite = ref(false)
const groupId = ref<number | null>(null)
const bindings = ref<Array<{ group_id: number | null; prefix: string }>>([])
const billingMode = ref<ApiKeyBillingMode>('auto')
const subscriptionId = ref<number | null>(null)
const values = reactive<Record<string, string>>({
  status: 'inactive',
  fast_mode_policy: 'follow_request',
})
const limits = reactive<Record<string, number | string>>({})
const booleans = reactive<Record<string, boolean>>({})
const neverExpires = ref(true)
const expiration = ref('')
const ipLists = reactive<Record<string, string>>({ ip_whitelist: '', ip_blacklist: '' })
const mappingRows = ref<ModelMappingRow[]>([])
let optionsGeneration = 0
const limitFields = [
  { key: 'quota', label: 'keys.quotaLimit', integer: false },
  { key: 'concurrency_limit', label: 'keys.concurrencyLimit', integer: true },
  { key: 'rpm_limit', label: 'keys.rpmLimit', integer: true },
  { key: 'rate_limit_5h', label: 'keys.rateLimit5h', integer: false },
  { key: 'rate_limit_1d', label: 'keys.rateLimit1d', integer: false },
  { key: 'rate_limit_7d', label: 'keys.rateLimit7d', integer: false },
] as const
const booleanFields = [
  { key: 'force_claude_1h_cache', label: 'keys.forceClaude1hCache' },
  { key: 'fallback_when_group_unavailable', label: 'keys.fallbackWhenGroupUnavailable' },
] as const
const ipFields = [
  { key: 'ip_whitelist', label: 'keys.ipWhitelist' },
  { key: 'ip_blacklist', label: 'keys.ipBlacklist' },
] as const
const billingOptions = computed(() =>
  ['auto', 'subscription', 'balance'].map((value) => ({
    value,
    label: t(`keys.billing.modes.${value}`),
  })),
)
const selectFields = computed(() => [
  {
    key: 'status',
    label: 'common.status',
    options: [
      { value: 'active', label: t('keys.status.active') },
      { value: 'inactive', label: t('keys.status.inactive') },
    ],
  },
  {
    key: 'fast_mode_policy',
    label: 'keys.fastModePolicyLabel',
    options: [
      { value: 'follow_request', label: t('keys.fastModePolicy.followRequest') },
      { value: 'force_on', label: t('keys.fastModePolicy.forceOn') },
      { value: 'force_ultrafast', label: t('keys.fastModePolicy.forceUltrafast') },
      { value: 'force_off', label: t('keys.fastModePolicy.forceOff') },
    ],
  },
])
const groupOptions = computed(() => {
  const subscription =
    enabled.billing && billingMode.value === 'subscription'
      ? subscriptions.value.find((item) => item.id === subscriptionId.value)
      : undefined
  const choices =
    enabled.billing && billingMode.value === 'subscription'
      ? subscriptionGroups.value
      : groups.value
  return choices
    .filter(
      (group) =>
        !subscription?.groups_restricted || subscription.applicable_groups.includes(group.id),
    )
    .map((group) => ({ value: group.id, label: group.display_name || group.name }))
})
watch(
  () => props.show,
  async (show) => {
    const generation = ++optionsGeneration
    if (!show) return
    for (const key of Object.keys(enabled)) delete enabled[key]
    for (const field of limitFields) limits[field.key] = 0
    for (const field of booleanFields) booleans[field.key] = false
    values.status = 'inactive'
    values.fast_mode_policy = 'follow_request'
    ipLists.ip_whitelist = ''
    ipLists.ip_blacklist = ''
    composite.value = false
    bindings.value = []
    groupId.value = null
    billingMode.value = 'auto'
    subscriptionId.value = null
    mappingRows.value = []
    neverExpires.value = true
    expiration.value = ''
    pending.value = [...props.keys]
    failures.value = []
    error.value = ''
    summary.value = ''
    confirmed.value = false
    groups.value = []
    subscriptions.value = []
    optionsLoading.value = true
    try {
      const [available, funding] = await Promise.all([
        userGroupsAPI.getAvailable(props.scope, undefined, false),
        keysAPI.getBillingOptions(props.scope),
      ])
      if (generation !== optionsGeneration) return
      groups.value = available
      subscriptions.value = funding
    } catch (cause) {
      if (generation === optionsGeneration)
        error.value = extractApiErrorMessage(cause, t('pikewayBulk.optionsFailed'))
    } finally {
      if (generation === optionsGeneration) optionsLoading.value = false
    }
  },
  { immediate: true },
)
let subscriptionGeneration = 0
watch(
  [() => props.show, () => props.scope, () => enabled.billing, billingMode, subscriptionId],
  async () => {
    const generation = ++subscriptionGeneration
    subscriptionGroups.value = []
    subscriptionGroupsLoading.value = false
    if (
      !props.show ||
      !enabled.billing ||
      billingMode.value !== 'subscription' ||
      !subscriptionId.value
    )
      return
    subscriptionGroupsLoading.value = true
    try {
      const available = await userGroupsAPI.getAvailable(props.scope, subscriptionId.value, false)
      if (generation === subscriptionGeneration) subscriptionGroups.value = available
    } catch (cause) {
      if (generation === subscriptionGeneration)
        error.value = extractApiErrorMessage(cause, t('pikewayBulk.optionsFailed'))
    } finally {
      if (generation === subscriptionGeneration) subscriptionGroupsLoading.value = false
    }
  },
)
function close() {
  if (!busy.value) emit('close')
}
function buildPatch(): UpdateApiKeyRequest {
  const patch: UpdateApiKeyRequest = {}
  for (const field of limitFields) {
    if (!enabled[field.key]) continue
    const raw = limits[field.key]
    const value = Number(raw)
    if (
      raw === '' ||
      !Number.isFinite(value) ||
      value < 0 ||
      (field.integer && (!Number.isInteger(value) || value > 2147483647))
    )
      throw new Error(t('pikewayBulk.invalidLimit'))
    patch[field.key] = value
  }
  for (const field of booleanFields)
    if (enabled[field.key]) patch[field.key] = booleans[field.key] ?? false
  if (enabled.status) patch.status = values.status as 'active' | 'inactive'
  if (enabled.fast_mode_policy)
    patch.fast_mode_policy = values.fast_mode_policy as UpdateApiKeyRequest['fast_mode_policy']
  for (const field of ipFields)
    if (enabled[field.key])
      patch[field.key] = (ipLists[field.key] || '')
        .split('\n')
        .map((line) => line.trim())
        .filter(Boolean)
  if (enabled.expires_at) {
    if (
      !neverExpires.value &&
      (!expiration.value || !Number.isFinite(new Date(expiration.value).getTime()))
    )
      throw new Error(t('keys.expirationDateHint'))
    patch.expires_at = neverExpires.value ? '' : new Date(expiration.value).toISOString()
  }
  if (enabled.model_mapping) {
    const issue = firstModelMappingIssue(
      validateModelMappingRows(mappingRows.value, KEY_REDIRECT_RULES),
    )
    if (mappingRows.value.length > 100) throw new Error(t('keys.modelRedirect.tooManyRules'))
    if (issue) throw new Error(t(`keys.modelRedirect.${issue}`))
    patch.model_mapping = mappingRowsToRecord(mappingRows.value)
  }
  if (enabled.routing) {
    const allowed = new Set(groupOptions.value.map((group) => group.value))
    patch.is_composite = composite.value
    if (!composite.value) {
      if (!groupId.value || !allowed.has(groupId.value)) throw new Error(t('keys.groupRequired'))
      patch.group_id = groupId.value
    } else {
      if (!bindings.value.length || bindings.value.length > 20)
        throw new Error(t('keys.composite.mappingRequired'))
      const prefixes = new Set<string>()
      const selectedGroups = new Set<number>()
      patch.composite_groups = bindings.value.map((binding) => {
        if (!binding.group_id || !allowed.has(binding.group_id))
          throw new Error(t('keys.composite.groupRequired'))
        const prefix = binding.prefix.trim()
        if (!/^[A-Za-z0-9_-]{1,32}$/.test(prefix))
          throw new Error(t('keys.composite.prefixInvalid'))
        if (prefixes.has(prefix.toLowerCase())) throw new Error(t('keys.composite.prefixDuplicate'))
        if (selectedGroups.has(binding.group_id))
          throw new Error(t('keys.composite.groupDuplicate'))
        prefixes.add(prefix.toLowerCase())
        selectedGroups.add(binding.group_id)
        return { group_id: binding.group_id, prefix }
      })
    }
  }
  if (enabled.billing) {
    if (
      billingMode.value === 'subscription' &&
      !subscriptions.value.some((item) => item.id === subscriptionId.value)
    )
      throw new Error(t('keys.billing.subscriptionRequired'))
    patch.billing_mode = billingMode.value
    patch.preferred_subscription_id =
      billingMode.value === 'subscription' ? subscriptionId.value : null
  }
  if (!Object.keys(patch).length) throw new Error(t('pikewayBulk.chooseFields'))
  return patch
}
async function submit() {
  if (
    busy.value ||
    !confirmed.value ||
    !pending.value.length ||
    optionsLoading.value ||
    subscriptionGroupsLoading.value
  )
    return
  error.value = ''
  let patch: UpdateApiKeyRequest
  try {
    patch = buildPatch()
  } catch (cause) {
    error.value = (cause as Error).message
    return
  }
  busy.value = true
  try {
    const targets = [...pending.value]
    const results = await pikewayUpdateKeys(targets, patch, {
      managed: t('pikewayBulk.managed'),
      locked: t('keys.teamOwnerDisabledHint'),
    })
    const succeeded = results.filter((result) => result.success).map((result) => result.id)
    failures.value = results
      .filter((result) => !result.success)
      .map((result) => ({
        id: result.id,
        name: targets.find((key) => key.id === result.id)?.name || '',
        message: extractApiErrorMessage(result.error, t('keys.failedToSave')),
      }))
    pending.value = targets.filter((key) => !succeeded.includes(key.id))
    summary.value = t('pikewayBulk.result', {
      success: succeeded.length,
      failed: failures.value.length,
    })
    confirmed.value = false
    emit('completed', succeeded)
  } finally {
    busy.value = false
  }
}
</script>
