import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import AppTopbar from '../../src/components/AppTopbar.vue'
import ConnectionBanner from '../../src/components/ConnectionBanner.vue'
import DesktopShell from '../../src/components/DesktopShell.vue'
import MobileTopbar from '../../src/components/MobileTopbar.vue'

/**
 * Connection state must be assertable from the UI (E2E/debug), not only in the
 * store: both topbars expose the same `sse-status` hook and a data-state value.
 */
const handlers = {
  onTheme: vi.fn(),
  onSearch: vi.fn(),
}
const mobileHandlers = {
  bossSite: 'Boss',
  onSitePanel: vi.fn(),
  ...handlers,
}

describe('SSE connection status in the topbars', () => {
  it('renders connected/disconnected on desktop', () => {
    const wrapper = mount(AppTopbar, { props: { connected: true, ...handlers } })
    const status = wrapper.get('[data-testid="sse-status"]')
    expect(status.attributes('data-state')).toBe('connected')
    expect(status.text()).toContain('已连接')

    const offline = mount(AppTopbar, { props: { connected: false, ...handlers } })
    expect(offline.get('[data-testid="sse-status"]').attributes('data-state')).toBe('disconnected')
    expect(offline.get('[data-testid="sse-status"]').text()).toContain('重连中')
  })

  it('keeps only brand, connection, search and theme on the desktop topbar', async () => {
    const onSearch = vi.fn()
    const onTheme = vi.fn()
    const wrapper = mount(AppTopbar, { props: { connected: true, onSearch, onTheme } })
    expect(wrapper.text()).toContain('Agent Groups')
    expect(wrapper.find('[data-testid="site-pill"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="topbar-settings"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="search-trigger"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="theme-toggle"]').exists()).toBe(true)
    await wrapper.get('[data-testid="search-trigger"]').trigger('click')
    await wrapper.get('[data-testid="theme-toggle"]').trigger('click')
    expect(onSearch).toHaveBeenCalledTimes(1)
    expect(onTheme).toHaveBeenCalledTimes(1)
  })

  it('renders connected/disconnected on mobile', () => {
    const wrapper = mount(MobileTopbar, { props: { connected: true, ...mobileHandlers } })
    expect(wrapper.get('[data-testid="sse-status"]').attributes('data-state')).toBe('connected')

    const offline = mount(MobileTopbar, { props: { connected: false, ...mobileHandlers } })
    expect(offline.get('[data-testid="sse-status"]').attributes('data-state')).toBe('disconnected')
  })
})

describe('connection lost banner', () => {
  it('shows 连接断了，正在重连 while reconnecting or offline and hides it when live', () => {
    for (const status of ['reconnecting', 'offline'] as const) {
      const wrapper = mount(ConnectionBanner, { props: { status } })
      const banner = wrapper.get('[data-testid="connection-banner"]')
      expect(banner.text()).toContain('连接断了，正在重连')
      expect(banner.attributes('role')).toBe('status')
    }
    for (const status of ['live', 'connecting', 'idle'] as const) {
      const wrapper = mount(ConnectionBanner, { props: { status } })
      expect(wrapper.find('[data-testid="connection-banner"]').exists()).toBe(false)
    }
  })

  it('renders inside the desktop shell below the topbar and keeps the page interactive', async () => {
    const wrapper = mount(DesktopShell, {
      props: {
        detail: false,
        page: 'leaders',
        section: 'leaders',
        active: 'leaders',
        connected: false,
        connectionStatus: 'reconnecting',
        onTheme: vi.fn(),
        onSearch: vi.fn(),
        onNavigate: vi.fn(),
      },
      slots: { default: '<div data-testid="page-content">content</div>' },
    })
    expect(wrapper.get('[data-testid="connection-banner"]').text()).toContain('连接断了，正在重连')
    expect(wrapper.find('[data-testid="page-content"]').exists()).toBe(true)

    await wrapper.setProps({ connectionStatus: 'live' })
    expect(wrapper.find('[data-testid="connection-banner"]').exists()).toBe(false)
  })
})
