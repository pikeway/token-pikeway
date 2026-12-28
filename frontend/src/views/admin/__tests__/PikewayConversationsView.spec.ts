import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '@/api/pikewayConversations'
import ConversationSettingsDialog from '@/components/pikeway/ConversationSettingsDialog.vue'
import PikewayConversationsView from '../PikewayConversationsView.vue'

// PikewayConversationsView.spec.ts checks the request filters, the "off" notice and that
// saved settings reach the server and the page.

vi.mock('@/api/pikewayConversations')
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn() }),
}))
vi.mock('vue-i18n', async (original) => ({
  ...(await original<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key, locale: { value: 'en' } }),
}))

const row = {
  id: 9,
  created_at: '2026-12-28T00:00:00Z',
  user_id: 2,
  user_email: 'u@example.com',
  provider_id: 4,
  provider_name: 'acc',
  conversation: 'k',
  preview: 'hello',
  message_count: 3,
  status: 200,
} as api.ConversationRow

const off = {
  enabled: false,
  retention_days: 14,
  max_gb: 20,
  usage: { requests: 0, bytes: 0 },
  full: false,
}

function render() {
  return mount(PikewayConversationsView, {
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        TablePageLayout: {
          template:
            '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>',
        },
        DataTable: {
          props: ['data'],
          template:
            '<div><div v-for="row in data" :key="row.id"><slot name="cell-user" :row="row" /><slot name="cell-content" :row="row" /></div></div>',
        },
        BaseDialog: {
          props: ['show'],
          template: '<div v-if="show"><slot /><slot name="footer" /></div>',
        },
        Icon: true,
      },
    },
  })
}

describe('PikewayConversationsView', () => {
  beforeEach(() => {
    vi.mocked(api.listConversations).mockReset().mockResolvedValue([row])
    vi.mocked(api.getConversationSettings).mockReset().mockResolvedValue(off)
    vi.mocked(api.saveConversationSettings).mockReset().mockResolvedValue()
  })

  it('shows one row per conversation until a conversation is opened', async () => {
    const page = render()
    await flushPromises()
    expect(api.listConversations).toHaveBeenLastCalledWith(expect.objectContaining({ latest: 1 }))
    const buttons = page.findAll('button')
    await buttons.find((b) => b.text() === 'conversations.messages')!.trigger('click')
    expect(api.listConversations).toHaveBeenLastCalledWith(
      expect.objectContaining({ conversation: 'k', latest: undefined }),
    )
    await buttons.find((b) => b.text() === 'u@example.com')!.trigger('click')
    expect(api.listConversations).toHaveBeenLastCalledWith(expect.objectContaining({ user_id: 2 }))
  })

  it('says that recording is off and saves new settings', async () => {
    const page = render()
    await flushPromises()
    expect(page.text()).toContain('conversations.off')
    await page
      .findAll('button')
      .find((b) => b.text() === 'conversations.settings')!
      .trigger('click')
    const dialog = page.findComponent(ConversationSettingsDialog)
    await dialog.find('[role="switch"]').trigger('click')
    await dialog.find('input[type="number"]').setValue(90)
    vi.mocked(api.getConversationSettings).mockResolvedValue({ ...off, enabled: true })
    await dialog.find('form').trigger('submit')
    await flushPromises()
    expect(api.saveConversationSettings).toHaveBeenCalledWith({
      enabled: true,
      retention_days: 90,
      max_gb: 20,
    })
    expect(page.text()).not.toContain('conversations.off')
  })
})
