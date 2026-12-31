// schedulingThresholds.ts lists the platforms whose providers support a scheduling threshold,
// shared by the settings form and the provider forms.
import type { SchedulingThresholdPlatformType } from '@/api/admin/settings.types'

/**
 * These platforms define the scheduling-threshold controls shared with the
 * server's AllowedSchedulingThresholdPlatforms allowlist and the settings form,
 * and decide which provider forms offer an individual threshold.
 * DeepSeek uses balance observations for scheduling eligibility and is excluded
 * from this quota-percentage threshold platform list.
 */
export const SCHEDULING_THRESHOLD_PLATFORMS: SchedulingThresholdPlatformType[] = [
  'openai',
  'anthropic',
  'grok',
  'kimi',
  'zhipu',
  'minimax',
  'command_code',
  'ollama_cloud',
]
