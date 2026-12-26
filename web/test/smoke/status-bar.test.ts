import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import GlobalNav from '../../src/components/GlobalNav.vue'
import DesktopShell, { COMPACT_NAV_WIDTH } from '../../src/components/DesktopShell.vue'

function mountNav(overrides: Record<string, unknown> = {}) {
  return mount(GlobalNav, {
    props: {
      active: 'leaders',
      onNavigate: vi.fn(),
      version: '1.2.3',
      offline: 0,
      ...overrides,
    },
  })
}

describe('GlobalNav status footer', () => {
  it('shows the hub version and keeps the footer free of team/leader summaries', () => {
    const wrapper = mountNav()
    expect(wrapper.get('[data-testid="foot-version"]').text()).toBe('v1.2.3')
    expect(wrapper.find('[data-testid="foot-leaders"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="foot-leaders-state"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="foot-nodes-state"]').exists()).toBe(false)
    expect(wrapper.find('.foot-kicker').exists()).toBe(false)
    const text = wrapper.get('.side-foot').text()
    expect(text).not.toContain('团队')
    expect(text).not.toContain('Leader')
  })

  it('151 lists each node with its name and online/offline state', () => {
    const wrapper = mountNav({
      nodes: [
        { id: 'node-1', name: '构建机', status: 'online' },
        { id: 'node-2', name: '备份机', status: 'offline' },
        { id: 'node-3', name: '', status: 'recently_lost' },
        { id: 'node-old', name: '已吊销', status: 'revoked' },
      ],
    })
    expect(wrapper.get('[data-testid="foot-version"]').text()).toBe('v1.2.3')
    const rows = wrapper.findAll('[data-testid="foot-node"]')
    expect(rows).toHaveLength(3)
    expect(rows.map((row) => row.attributes('data-node-id'))).toEqual(['node-1', 'node-2', 'node-3'])
    expect(rows.map((row) => row.attributes('data-status'))).toEqual(['online', 'offline', 'recently_lost'])
    expect(rows[0]!.get('.foot-node-name').text()).toBe('构建机')
    expect(rows[0]!.get('.foot-node-state').text()).toBe('在线')
    expect(rows[1]!.get('.foot-node-state').text()).toBe('离线')
    expect(rows[2]!.get('.foot-node-name').text()).toBe('node-3')
    expect(rows[2]!.get('.foot-node-state').text()).toBe('失联')
    // Offline count derives from the node statuses, not the legacy prop.
    const offline = wrapper.get('[data-testid="foot-offline"]')
    expect(offline.text()).toBe('2 台机器离线')
  })

  it('151 caps the node list for long installs and exposes the rest in the tooltip', () => {
    const wrapper = mountNav({
      nodes: [
        { id: 'n1', name: '机器一', status: 'online' },
        { id: 'n2', name: '机器二', status: 'online' },
        { id: 'n3', name: '机器三', status: 'online' },
        { id: 'n4', name: '机器四', status: 'offline' },
        { id: 'n5', name: '机器五', status: 'online' },
      ],
    })
    expect(wrapper.findAll('[data-testid="foot-node"]')).toHaveLength(3)
    const more = wrapper.get('[data-testid="foot-nodes-more"]')
    expect(more.text()).toBe('+2 台机器')
    expect(more.attributes('title')).toContain('机器四（离线）')
    expect(more.attributes('title')).toContain('机器五（在线）')
  })

  it('keeps the offline line clickable to node settings', async () => {
    const onNavigate = vi.fn()
    const wrapper = mountNav({ offline: 2, onNavigate })
    const row = wrapper.get('[data-testid="foot-offline"]')
    expect(row.text()).toBe('2 台机器离线')
    await row.trigger('click')
    expect(onNavigate).toHaveBeenCalledWith('/settings/nodes')
  })

  it('hides the offline line when every node is online and keeps the empty placeholder', () => {
    const wrapper = mountNav({ offline: 0 })
    expect(wrapper.find('[data-testid="foot-offline"]').exists()).toBe(false)
    const empty = mountNav({ version: '', offline: undefined })
    expect(empty.get('[data-testid="foot-version"]').text()).toBe('v—')
    expect(empty.find('[data-testid="foot-offline"]').exists()).toBe(false)
    expect(mountNav({ nodes: [{ id: 'n1', name: '机器一', status: 'online' }] }).find('[data-testid="foot-offline"]').exists()).toBe(false)
  })
})

describe('DesktopShell narrow sidebar (feedback 152)', () => {
  function mountShell() {
    return mount(DesktopShell, {
      props: {
        detail: false,
        page: 'projects',
        section: 'projects',
        active: 'projects',
        connected: true,
        connectionStatus: 'live' as const,
        onTheme: vi.fn(),
        onNavigate: vi.fn(),
        version: '1.2.3',
        nodes: [
          { id: 'node-1', name: '构建机', status: 'online' },
          { id: 'node-2', name: '备份机', status: 'offline' },
        ],
      },
      slots: { default: '<div data-testid="page-content">page</div>' },
    })
  }

  it('151 passes the node list through the shell into the footer', () => {
    const wrapper = mountShell()
    expect(wrapper.findAll('[data-testid="foot-node"]')).toHaveLength(2)
    expect(wrapper.get('[data-testid="foot-offline"]').text()).toBe('1 台机器离线')
  })

  it('switches to the icon-only compact nav when labels no longer fit instead of truncating', async () => {
    expect(COMPACT_NAV_WIDTH).toBeGreaterThanOrEqual(124)
    const wrapper = mountShell()
    const nav = () => wrapper.get('.global-nav')
    const shell = () => wrapper.get('[data-testid="app-shell"]')
    const resizer = () => wrapper.get('.nav-resizer')
    expect(nav().classes()).not.toContain('compact')
    expect(shell().classes()).not.toContain('nav-compact')

    // 208 → 160: still wide enough for the labels.
    await resizer().trigger('keydown', { key: 'ArrowLeft' })
    await resizer().trigger('keydown', { key: 'ArrowLeft' })
    await resizer().trigger('keydown', { key: 'ArrowLeft' })
    await nextTick()
    expect(nav().classes()).not.toContain('compact')

    // 160 → 128: narrower than the label width, so switch to icon-only (no truncated text).
    await resizer().trigger('keydown', { key: 'ArrowLeft' })
    await resizer().trigger('keydown', { key: 'ArrowLeft' })
    await nextTick()
    expect(nav().classes()).toContain('compact')
    expect(shell().classes()).toContain('nav-compact')

    // Widening back restores the text nav.
    await resizer().trigger('keydown', { key: 'ArrowRight' })
    await resizer().trigger('keydown', { key: 'ArrowRight' })
    await nextTick()
    expect(nav().classes()).not.toContain('compact')
  })
})
