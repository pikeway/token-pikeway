import { describe, expect, it } from 'vitest'
import { reactive, ref } from 'vue'
import { createRiskControlDraft, riskThresholdDefaults } from '../configDraft'
import { usePikewayEngineDraft } from '../pikewayEngineDraft'
import type {
  ContentModerationConfig,
  ContentModerationAPIKeyStatus,
  ContentModerationTestAuditResult,
} from '@/api/admin/riskControl'

/** pikewayEngineDraft.spec.ts checks per-engine unsaved credentials, statuses and threshold defaults. */
describe('Pikeway engine drafts', () => {
  it('keeps entered keys, deletion, metadata and thresholds across switches', () => {
    const form = reactive(createRiskControlDraft())
    const deletes = ref<string[]>([])
    const tests = ref<ContentModerationAPIKeyStatus[]>([])
    const metadata = reactive<Record<string, { priority: number; note: string }>>({})
    const result = ref<ContentModerationTestAuditResult | null>(null)
    const drafts = usePikewayEngineDraft(form, deletes, tests, metadata, result)
    drafts.reset({
      ...form,
      thresholds: { sexual: 0.65 },
      engine: 'openai',
    } as unknown as ContentModerationConfig)
    form.api_keys_text = 'openai-draft'
    form.thresholds.sexual = 72
    deletes.value = ['openai-hash']
    drafts.select('typesafe')
    expect(form.base_url).toBe('https://api.typesafe.ai')
    expect(form.api_keys_text).toBe('')
    expect(form.thresholds).toEqual(riskThresholdDefaults)
    expect(deletes.value).toEqual([])
    form.api_keys_text = 'typesafe-draft'
    form.thresholds.sexual = 89
    drafts.select('openai')
    expect(form.api_keys_text).toBe('openai-draft')
    expect(form.thresholds.sexual).toBe(72)
    expect(deletes.value).toEqual(['openai-hash'])
    const request = drafts.build()
    expect('payload' in request).toBe(true)
    if ('payload' in request) {
      expect(request.payload.engine).toBe('openai')
      expect(request.payload.engine_configs?.typesafe?.api_key_entries?.[0]?.api_key).toBe(
        'typesafe-draft',
      )
      expect(request.payload.engine_configs?.typesafe?.thresholds?.sexual).toBe(0.89)
    }
  })
})
