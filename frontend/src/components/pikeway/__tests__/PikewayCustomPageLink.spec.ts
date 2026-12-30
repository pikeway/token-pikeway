import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import PikewayCustomPageLink from '../PikewayCustomPageLink.vue'

// PikewayCustomPageLink.spec.ts checks pointer dragging without turning a drag
// into navigation or suppressing keyboard activation of the underlying link.

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

describe('Pikeway custom page link', () => {
  it('moves inside the container and preserves keyboard activation', async () => {
    const host = document.createElement('div')
    Object.defineProperties(host, {
      clientWidth: { value: 500 },
      clientHeight: { value: 300 },
    })
    document.body.append(host)
    const wrapper = mount(PikewayCustomPageLink, {
      attachTo: host,
      props: { href: 'https://example.com' },
      global: { stubs: { Icon: true } },
    })
    try {
      const anchor = wrapper.get('a')
      Object.defineProperties(anchor.element.parentElement!, {
        clientWidth: { value: 500 },
        clientHeight: { value: 300 },
      })
      const pointer = (type: string, values: Record<string, unknown>) => {
        const event = new Event(type, { bubbles: true })
        for (const [key, value] of Object.entries(values))
          Object.defineProperty(event, key, { value })
        anchor.element.dispatchEvent(event)
      }
      pointer('pointerdown', {
        isPrimary: true,
        pointerId: 1,
        pointerType: 'mouse',
        button: 0,
        clientX: 450,
        clientY: 10,
      })
      pointer('pointermove', { pointerId: 1, clientX: 200, clientY: 150 })
      pointer('pointerup', { pointerId: 1 })
      await nextTick()
      expect((anchor.element as HTMLElement).style.top).toBe('140px')
      const pointerClick = new MouseEvent('click', { bubbles: true, cancelable: true, detail: 1 })
      anchor.element.dispatchEvent(pointerClick)
      expect(pointerClick.defaultPrevented).toBe(true)
      const keyboardClick = new MouseEvent('click', { bubbles: true, cancelable: true, detail: 0 })
      anchor.element.addEventListener('click', (event) => event.preventDefault(), { once: true })
      expect(anchor.attributes('href')).toBe('https://example.com')
      expect(anchor.attributes('rel')).toBe('noopener noreferrer')
      expect(keyboardClick.detail).toBe(0)
    } finally {
      wrapper.unmount()
      host.remove()
    }
  })
})
