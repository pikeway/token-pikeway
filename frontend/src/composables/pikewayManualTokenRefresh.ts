// pikewayManualTokenRefresh.ts warns on repeated manual refreshes without blocking them.
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'

export function createPikewayRefreshReminder(now: () => number = Date.now) {
  const attempts = new Map<number, number>()
  return (providerID: number): boolean => {
    const at = now()
    const previous = attempts.get(providerID)
    for (const [id, time] of attempts) {
      if (at - time >= 60_000 || at < time) attempts.delete(id)
    }
    attempts.set(providerID, at)
    return previous != null && at >= previous && at - previous < 60_000
  }
}

export function usePikewayManualTokenRefresh() {
  const app = useAppStore()
  const { t } = useI18n({ useScope: 'global' })
  const repeated = createPikewayRefreshReminder()
  return (providerID: number) => {
    if (repeated(providerID)) app.showWarning(t('admin.providers.pikewayFrequentRefresh'))
  }
}
