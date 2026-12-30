import { ref } from 'vue'
import type { Ref } from 'vue'
import type {
  ContentModerationConfig,
  ContentModerationAPIKeyStatus,
  ContentModerationTestAuditResult,
  UpdateContentModerationConfig,
} from '@/api/admin/riskControl'
import type { PikewayModerationEngine } from '@/api/admin/pikewayModeration'
import {
  createRiskControlDraft,
  riskThresholdsFromConfig,
  buildRiskControlConfigRequest,
} from './configDraft'
import type { RiskControlDraft, APIKeyMetadataDraft, RiskControlConfigResult } from './configDraft'

/** pikewayEngineDraft.ts preserves each profile's pending credentials and thresholds while switching. */
const profileFields = [
  'base_url',
  'model',
  'proxy_id',
  'api_keys_text',
  'api_key_configured',
  'api_key_masked',
  'api_key_count',
  'api_key_masks',
  'api_key_statuses',
  'api_keys_mode',
  'clear_api_key',
  'timeout_ms',
  'retry_count',
  'thresholds',
] as const

type Snapshot = {
  form: Record<string, unknown>
  deletes: string[]
  tests: ContentModerationAPIKeyStatus[]
  metadata: Record<string, APIKeyMetadataDraft>
  result: ContentModerationTestAuditResult | null
}

function copy<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T
}

export function usePikewayEngineDraft(
  form: RiskControlDraft,
  deletes: Ref<string[]>,
  tests: Ref<ContentModerationAPIKeyStatus[]>,
  metadata: Record<string, APIKeyMetadataDraft>,
  result: Ref<ContentModerationTestAuditResult | null>,
) {
  const engine = ref<PikewayModerationEngine>('openai')
  const userExceptions = ref('')
  const drafts = new Map<PikewayModerationEngine, Snapshot>()
  const visited = new Set<PikewayModerationEngine>()
  const target = form as unknown as Record<string, unknown>

  function snapshot(): Snapshot {
    return {
      form: Object.fromEntries(profileFields.map((key) => [key, copy(target[key])])),
      deletes: [...deletes.value],
      tests: copy(tests.value),
      metadata: copy(metadata),
      result: copy(result.value),
    }
  }
  function restore(value: Snapshot) {
    Object.assign(target, copy(value.form))
    deletes.value = [...value.deletes]
    tests.value = copy(value.tests)
    for (const key of Object.keys(metadata)) delete metadata[key]
    Object.assign(metadata, copy(value.metadata))
    result.value = copy(value.result)
  }
  function fromConfig(
    config: ContentModerationConfig | undefined,
    selected: PikewayModerationEngine,
  ): Snapshot {
    const defaults = createRiskControlDraft()
    const values: Record<string, unknown> = {
      ...defaults,
      ...config,
      api_keys_text: '',
      api_keys_mode: 'append',
      clear_api_key: false,
      thresholds: riskThresholdsFromConfig(config?.thresholds),
    }
    if (!config && selected === 'typesafe')
      Object.assign(values, { base_url: 'https://api.typesafe.ai', model: 'jev-latest' })
    const rows = config?.api_key_statuses ?? []
    return {
      form: Object.fromEntries(profileFields.map((key) => [key, copy(values[key])])),
      deletes: [],
      tests: [],
      metadata: Object.fromEntries(
        rows.map((row) => [row.key_hash, { priority: row.priority, note: row.note }]),
      ),
      result: null,
    }
  }
  function reset(config: ContentModerationConfig) {
    userExceptions.value = config.cyber_policy_user_allowlist ?? ''
    drafts.clear()
    visited.clear()
    engine.value = config.engine ?? 'openai'
    for (const selected of ['openai', 'typesafe'] as const) {
      drafts.set(
        selected,
        fromConfig(
          config.engine_configs?.[selected] ?? (engine.value === selected ? config : undefined),
          selected,
        ),
      )
    }
    restore(drafts.get(engine.value)!)
  }
  function select(selected: PikewayModerationEngine) {
    if (selected === engine.value) return
    drafts.set(engine.value, snapshot())
    visited.add(engine.value)
    engine.value = selected
    restore(drafts.get(selected) ?? fromConfig(undefined, selected))
  }
  function build(): RiskControlConfigResult {
    const current = buildRiskControlConfigRequest(form, deletes.value, metadata)
    if ('error' in current) return current
    const profiles: Partial<Record<PikewayModerationEngine, UpdateContentModerationConfig>> = {}
    for (const selected of visited) {
      if (selected === engine.value) continue
      const saved = drafts.get(selected)!
      const savedForm = Object.assign(createRiskControlDraft(), copy(saved.form))
      const request = buildRiskControlConfigRequest(savedForm, saved.deletes, saved.metadata)
      if ('error' in request) return request
      profiles[selected] = request.payload
    }
    current.payload.cyber_policy_user_allowlist = userExceptions.value
    current.payload.engine = engine.value
    current.payload.engine_configs = profiles
    return current
  }
  return { engine, userExceptions, reset, select, build }
}
