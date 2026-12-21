import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import AppTopbar from '../../src/components/AppTopbar.vue'
import MobileTopbar from '../../src/components/MobileTopbar.vue'

/**
 * Connection state must be assertable from the UI (E2E/debug), not only in the
 * store: both topbars expose the same `sse-status` hook and a data-state value.
 */
const handlers = {
  onSitePanel: vi.fn(),
  onTheme: vi.fn(),
  onSettings: vi.fn(),
  onSearch: vi.fn(),
}

describe('SSE connection status in the topbars', () => {
  it('renders connected/disconnected on desktop', () => {
    const wrapper = mount(AppTopbar, { props: { bossSite: 'Boss', connected: true, ...handlers } })
    const status = wrapper.get('[data-testid="sse-status"]')
    expect(status.attributes('data-state')).toBe('connected')
    expect(status.text()).toContain('已连接')

    const offline = mount(AppTopbar, { props: { bossSite: 'Boss', connected: false, ...handlers } })
    expect(offline.get('[data-testid="sse-status"]').attributes('data-state')).toBe('disconnected')
    expect(offline.get('[data-testid="sse-status"]').text()).toContain('重连中')
  })

  it('renders connected/disconnected on mobile', () => {
    const wrapper = mount(MobileTopbar, { props: { bossSite: 'Boss', connected: true, ...handlers } })
    expect(wrapper.get('[data-testid="sse-status"]').attributes('data-state')).toBe('connected')

    const offline = mount(MobileTopbar, { props: { bossSite: 'Boss', connected: false, ...handlers } })
    expect(offline.get('[data-testid="sse-status"]').attributes('data-state')).toBe('disconnected')
  })
})
