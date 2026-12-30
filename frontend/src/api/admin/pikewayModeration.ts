import type { ContentModerationConfig, UpdateContentModerationConfig } from './riskControl'

/** pikewayModeration.ts defines independent audit profiles and provenance. */
export type PikewayModerationEngine = 'openai' | 'typesafe'

export interface PikewayModerationConfig {
  cyber_policy_user_allowlist?: string
  engine?: PikewayModerationEngine
  engine_configs?: Partial<Record<PikewayModerationEngine, ContentModerationConfig>>
}

export interface PikewayModerationUpdate {
  cyber_policy_user_allowlist?: string
  engine?: PikewayModerationEngine
  engine_configs?: Partial<Record<PikewayModerationEngine, UpdateContentModerationConfig>>
}

export interface PikewayModerationMeta {
  engine: PikewayModerationEngine
  model?: string
  rules_version?: string
  skipped_images: number
}

export interface PikewayModerationProvenance {
  engine_meta?: PikewayModerationMeta
}
