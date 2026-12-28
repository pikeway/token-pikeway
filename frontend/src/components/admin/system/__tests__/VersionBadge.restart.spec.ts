import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import VersionBadge from '../VersionBadge.vue'

// VersionBadge.restart.spec.ts checks the readiness probes after a service restart: the page
// waits for the service, reports a missing answer, and stops probing once it is left.

const { probeServiceHealth, restartService, showError } = vi.hoisted(() => ({
  probeServiceHealth: vi.fn(),
  restartService: vi.fn(),
  showError: vi.fn(),
}))
vi.mock('@/api/admin/system', () => ({
  performUpdate: vi.fn(),
  rollback: vi.fn(),
  getRollbackVersions: vi.fn(),
  restartService,
  probeServiceHealth,
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isAdmin: true }) }))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    currentVersion: '1.2.3',
    buildType: 'release',
    fetchVersion: vi.fn(),
    showError,
  }),
}))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key }),
}))

describe('VersionBadge restart', () => {
  const reload = vi.fn()

  beforeEach(() => {
    vi.useFakeTimers()
    vi.spyOn(console, 'log').mockImplementation(() => {})
    vi.stubGlobal('location', { ...window.location, reload })
    reload.mockReset()
    showError.mockReset()
    probeServiceHealth.mockReset()
    restartService.mockReset().mockRejectedValue(new Error('connection closed'))
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  // startRestart opens the version menu and presses its restart button.
  async function startRestart() {
    const wrapper = mount(VersionBadge, { global: { stubs: { Icon: true } } })
    await wrapper.get('[data-testid="version-badge-trigger"]').trigger('click')
    await wrapper.get('button[title="version.restartNow"]').trigger('click')
    await flushPromises()
    return wrapper
  }

  it('keeps probing a slow service and reloads once it answers', async () => {
    probeServiceHealth.mockRejectedValue(new Error('refused'))
    const wrapper = await startRestart()
    await vi.advanceTimersByTimeAsync(28_000)
    expect(reload).not.toHaveBeenCalled()
    probeServiceHealth.mockResolvedValue(true)
    await vi.advanceTimersByTimeAsync(1_000)
    expect(reload).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('reports a service that never answers instead of reloading', async () => {
    probeServiceHealth.mockResolvedValue(false)
    const wrapper = await startRestart()
    await vi.advanceTimersByTimeAsync(120_000)
    expect(reload).not.toHaveBeenCalled()
    expect(showError).toHaveBeenCalledExactlyOnceWith('version.restartTimeout')
    wrapper.unmount()
  })

  it('stops after the page is left', async () => {
    probeServiceHealth.mockResolvedValue(true)
    const wrapper = await startRestart()
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(120_000)
    expect(probeServiceHealth).not.toHaveBeenCalled()
    expect(reload).not.toHaveBeenCalled()
  })
})
