import { mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it, vi } from 'vitest'
import AppTopbar from '../../src/components/AppTopbar.vue'
import ConnectionBanner from '../../src/components/ConnectionBanner.vue'
import DesktopShell from '../../src/components/DesktopShell.vue'
import { useEventsStore } from '../../src/stores/events'

/**
 * Connection state must be assertable from the UI (E2E/debug), not only in the
 * store: the desktop topbar exposes the `sse-status` hook and a data-state value,
 * and only a live stream is shown as connected (no fake green while connecting).
 */
const handlers = {
  onTheme: vi.fn(),
}

describe('SSE connection status in the desktop topbar', () => {
  it('shows 已连接 with a green dot only while the stream is live', () => {
    const live = mount(AppTopbar, { props: { connected: true, status: 'live', ...handlers } })
    const chip = live.get('[data-testid="sse-status"]')
    expect(chip.attributes('data-state')).toBe('connected')
    expect(chip.text()).toContain('已连接')
    expect(live.get('.dot').classes()).not.toContain('off')
    expect(live.get('.dot').classes()).not.toContain('busy')
    expect(chip.attributes('title')).toContain('已连接')

    // First load / handshake: neither idle nor connecting may look connected.
    for (const status of ['idle', 'connecting'] as const) {
      const wrapper = mount(AppTopbar, { props: { connected: false, status, ...handlers } })
      const state = wrapper.get('[data-testid="sse-status"]')
      expect(state.attributes('data-state'), status).toBe('connecting')
      expect(state.text(), status).toContain('连接中')
      expect(state.text(), status).not.toContain('已连接')
      expect(wrapper.get('.dot').classes()).toContain('busy')
      expect(wrapper.get('.dot').classes()).not.toContain('off')
    }

    // Lost / offline / auth failures are distinct and never show 已连接.
    for (const [status, label] of [
      ['reconnecting', '重连中'],
      ['offline', '已离线'],
      ['unauthorized', '鉴权失败'],
    ] as const) {
      const wrapper = mount(AppTopbar, { props: { connected: false, status, ...handlers } })
      const state = wrapper.get('[data-testid="sse-status"]')
      expect(state.attributes('data-state'), status).toBe('disconnected')
      expect(state.text(), status).toContain(label)
      expect(state.text(), status).not.toContain('已连接')
      expect(wrapper.get('.dot').classes()).toContain('off')
    }
  })

  it('keeps the legacy connected boolean mapping (true live / false reconnecting)', () => {
    const wrapper = mount(AppTopbar, { props: { connected: true, ...handlers } })
    expect(wrapper.get('[data-testid="sse-status"]').attributes('data-state')).toBe('connected')
    expect(wrapper.get('[data-testid="sse-status"]').text()).toContain('已连接')

    const offline = mount(AppTopbar, { props: { connected: false, ...handlers } })
    expect(offline.get('[data-testid="sse-status"]').attributes('data-state')).toBe('disconnected')
    expect(offline.get('[data-testid="sse-status"]').text()).toContain('重连中')
  })

  it('keeps only brand, connection and theme on the desktop topbar (search removed)', async () => {
    const onTheme = vi.fn()
    const wrapper = mount(AppTopbar, { props: { connected: true, onTheme } })
    expect(wrapper.text()).toContain('Agent Groups')
    expect(wrapper.find('[data-testid="site-pill"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="topbar-settings"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="search-trigger"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="theme-toggle"]').exists()).toBe(true)
    await wrapper.get('[data-testid="theme-toggle"]').trigger('click')
    expect(onTheme).toHaveBeenCalledTimes(1)
  })

  it('wires App connected to status === live and passes events.restart to the banner', () => {
    const appSource = readFileSync(resolve(process.cwd(), 'src/App.vue'), 'utf8')
    expect(appSource).toMatch(/const connected = computed\(\(\) => events\.status === 'live'\)/)
    expect(appSource).toContain(':on-retry="retryConnection"')
    expect(appSource).toContain('events.restart()')
  })
})

describe('connection lost banner', () => {
  it('shows distinct copy for reconnecting, offline and auth failure, and hides when healthy', () => {
    const reconnecting = mount(ConnectionBanner, { props: { status: 'reconnecting' } })
    expect(reconnecting.get('[data-testid="connection-banner"]').text()).toContain('连接断了，正在重连')
    expect(reconnecting.get('[data-testid="connection-banner"]').attributes('role')).toBe('status')
    expect(reconnecting.get('[data-testid="connection-retry"]').text()).toBe('重试')

    const offline = mount(ConnectionBanner, { props: { status: 'offline' } })
    const offlineText = offline.get('[data-testid="connection-banner"]').text()
    expect(offlineText).toContain('已离线')
    expect(offlineText).not.toContain('正在重连')
    expect(offline.find('[data-testid="connection-retry"]').exists()).toBe(true)

    const unauthorized = mount(ConnectionBanner, { props: { status: 'unauthorized' } })
    const authText = unauthorized.get('[data-testid="connection-banner"]').text()
    expect(authText).toContain('鉴权失败')
    expect(authText).toContain('访问链接')
    expect(authText).not.toContain('正在重连')
    expect(unauthorized.find('[data-testid="connection-retry"]').exists()).toBe(true)

    for (const status of ['live', 'connecting', 'idle'] as const) {
      const wrapper = mount(ConnectionBanner, { props: { status } })
      expect(wrapper.find('[data-testid="connection-banner"]').exists()).toBe(false)
    }
  })

  it('retry calls onRetry, disables with feedback while retrying, re-enables on failure and hides when live', async () => {
    const onRetry = vi.fn()
    const wrapper = mount(ConnectionBanner, { props: { status: 'offline', onRetry } })
    const button = () => wrapper.get('[data-testid="connection-retry"]')
    expect(button().attributes('disabled')).toBeUndefined()

    await button().trigger('click')
    expect(onRetry).toHaveBeenCalledTimes(1)
    expect(button().attributes('disabled')).toBeDefined()
    expect(button().text()).toBe('重试中…')
    // A second click while the retry is in flight is ignored.
    await button().trigger('click')
    expect(onRetry).toHaveBeenCalledTimes(1)

    // events.restart() emits idle → connecting: keep the strip and its feedback
    // visible until the attempt settles.
    await wrapper.setProps({ status: 'idle' })
    await wrapper.setProps({ status: 'connecting' })
    expect(wrapper.find('[data-testid="connection-banner"]').exists()).toBe(true)
    expect(button().attributes('disabled')).toBeDefined()
    expect(wrapper.get('[data-testid="connection-banner"]').text()).toContain('正在重试连接')

    // Another failure switches copy and re-enables manual retry.
    await wrapper.setProps({ status: 'reconnecting' })
    expect(wrapper.get('[data-testid="connection-banner"]').text()).toContain('连接断了，正在重连')
    expect(button().attributes('disabled')).toBeUndefined()
    expect(button().text()).toBe('重试')

    await wrapper.setProps({ status: 'live' })
    expect(wrapper.find('[data-testid="connection-banner"]').exists()).toBe(false)

    // Auth failure offers the same manual retry, starting enabled again.
    await wrapper.setProps({ status: 'unauthorized' })
    const authButton = wrapper.get('[data-testid="connection-retry"]')
    expect(authButton.attributes('disabled')).toBeUndefined()
    expect(authButton.text()).toBe('重试')
  })

  it('clicking retry rebuilds the SSE connection through events.restart()', async () => {
    const fetchMock = vi.fn(() => Promise.reject(new Error('network down')))
    vi.stubGlobal('fetch', fetchMock)
    const Host = defineComponent({
      setup() {
        const events = useEventsStore()
        events.start()
        return () => h(ConnectionBanner, { status: events.status, onRetry: () => events.restart() })
      },
    })
    const wrapper = mount(Host)
    try {
      await vi.waitFor(() => expect(wrapper.find('[data-testid="connection-retry"]').exists()).toBe(true))
      expect(fetchMock).toHaveBeenCalledTimes(1)
      expect(wrapper.get('[data-testid="connection-banner"]').text()).toContain('连接断了，正在重连')

      await wrapper.get('[data-testid="connection-retry"]').trigger('click')
      await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    } finally {
      useEventsStore().stop()
      wrapper.unmount()
    }
  })

  it('renders inside the desktop shell below the topbar and keeps the page interactive', async () => {
    const onRetry = vi.fn()
    const wrapper = mount(DesktopShell, {
      props: {
        detail: false,
        page: 'leaders',
        section: 'leaders',
        active: 'leaders',
        connected: false,
        connectionStatus: 'reconnecting',
        onRetry,
        onTheme: vi.fn(),
        onNavigate: vi.fn(),
      },
      slots: { default: '<div data-testid="page-content">content</div>' },
    })
    expect(wrapper.get('[data-testid="connection-banner"]').text()).toContain('连接断了，正在重连')
    expect(wrapper.get('[data-testid="sse-status"]').attributes('data-state')).toBe('disconnected')
    expect(wrapper.find('[data-testid="page-content"]').exists()).toBe(true)

    await wrapper.get('[data-testid="connection-retry"]').trigger('click')
    expect(onRetry).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-testid="connection-retry"]').attributes('disabled')).toBeDefined()

    await wrapper.setProps({ connectionStatus: 'offline', connected: false })
    expect(wrapper.get('[data-testid="connection-banner"]').text()).toContain('已离线')
    expect(wrapper.get('[data-testid="sse-status"]').text()).toContain('已离线')

    await wrapper.setProps({ connectionStatus: 'live', connected: true })
    expect(wrapper.find('[data-testid="connection-banner"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="sse-status"]').attributes('data-state')).toBe('connected')
    expect(wrapper.get('[data-testid="sse-status"]').text()).toContain('已连接')
  })
})
