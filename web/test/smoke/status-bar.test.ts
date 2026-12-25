import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import GlobalNav from '../../src/components/GlobalNav.vue'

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
  it('shows only the app version', () => {
    const wrapper = mountNav()
    expect(wrapper.get('[data-testid="foot-version"]').text()).toBe('v1.2.3')
    expect(wrapper.find('[data-testid="foot-leaders"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="foot-leaders-state"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="foot-nodes"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="foot-nodes-state"]').exists()).toBe(false)
    expect(wrapper.find('.foot-kicker').exists()).toBe(false)
    const text = wrapper.get('.side-foot').text()
    expect(text).not.toContain('团队')
    expect(text).not.toContain('Leader')
    expect(text).not.toContain('Node')
  })

  it('hides the offline line when every node is online', () => {
    const wrapper = mountNav({ offline: 0 })
    expect(wrapper.find('[data-testid="foot-offline"]').exists()).toBe(false)
  })

  it('lists offline nodes as a clickable line to node settings', async () => {
    const onNavigate = vi.fn()
    const wrapper = mountNav({ offline: 2, onNavigate })
    const row = wrapper.get('[data-testid="foot-offline"]')
    expect(row.text()).toBe('2 台机器离线')
    await row.trigger('click')
    expect(onNavigate).toHaveBeenCalledWith('/settings/nodes')
  })

  it('renders a placeholder version for empty version and no offline line without data', () => {
    const wrapper = mountNav({ version: '', offline: undefined })
    expect(wrapper.get('[data-testid="foot-version"]').text()).toBe('v—')
    expect(wrapper.find('[data-testid="foot-offline"]').exists()).toBe(false)
  })
})
