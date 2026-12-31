import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { reactive } from 'vue'
import CustomPageView from '../CustomPageView.vue'

// CustomPageView.spec.ts checks that an obsolete Markdown request cannot replace the current page.

const { fetchPageMarkdown, params } = vi.hoisted(() => ({
  fetchPageMarkdown: vi.fn(),
  params: { value: { id: 'a' } as { id: string } },
}))
vi.mock('@/api/pages', () => ({ fetchPageMarkdown }))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    publicSettingsLoaded: true,
    cachedPublicSettings: {
      custom_menu_items: [
        { id: 'a', page_slug: 'a' },
        { id: 'b', page_slug: 'b' },
      ],
    },
  }),
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isAdmin: false }) }))
vi.mock('@/stores/adminSettings', () => ({
  useAdminSettingsStore: () => ({ customMenuItems: [] }),
}))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: params.value }) }))
vi.mock('vue-i18n', async (importOriginal) => {
  const { ref } = await import('vue')
  return {
    ...(await importOriginal<typeof import('vue-i18n')>()),
    useI18n: () => ({ t: (key: string) => key, locale: ref('en') }),
  }
})

describe('CustomPageView', () => {
  let wrapper: VueWrapper
  afterEach(() => wrapper.unmount())

  it('ignores the failure of an obsolete Markdown request', async () => {
    params.value = reactive({ id: 'a' })
    let failFirst: (reason: Error) => void = () => {}
    fetchPageMarkdown.mockImplementation((slug: string) =>
      slug === 'a'
        ? new Promise((_, reject) => (failFirst = reject))
        : Promise.resolve({ ok: true, status: 200, text: 'page b text', contentLanguage: '' }),
    )
    wrapper = mount(CustomPageView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          MotionTransition: { template: '<div><slot /></div>' },
          ContentSkeleton: true,
          EmptyState: true,
          Icon: true,
          PikewayCustomPageLink: true,
        },
      },
    })
    params.value.id = 'b'
    await flushPromises()
    expect(wrapper.text()).toContain('page b text')

    failFirst(new Error('network'))
    await flushPromises()
    expect(wrapper.text()).toContain('page b text')
    expect(wrapper.text()).not.toContain('customPage.markdownLoadFailed')
  })
})
