import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import GlobalNav from '../../src/components/GlobalNav.vue'
import type { TeamOverview } from '../../src/lib/teamSummary'

const summary: TeamOverview = {
  leaders: { total: 3, working: 1, idle: 2 },
  nodes: { total: 4, online: 3, offline: 1 },
}

function mountNav(overrides: Record<string, unknown> = {}) {
  return mount(GlobalNav, {
    props: {
      active: 'leaders',
      onNavigate: vi.fn(),
      summary,
      version: '1.2.3',
      ...overrides,
    },
  })
}

describe('GlobalNav status footer', () => {
  it('shows leader and node overviews with the app version', () => {
    const wrapper = mountNav()
    expect(wrapper.get('[data-testid="foot-leaders"]').text()).toContain('3')
    expect(wrapper.get('[data-testid="foot-leaders-state"]').text()).toContain('1')
    expect(wrapper.get('[data-testid="foot-leaders-state"]').text()).toContain('2')
    expect(wrapper.get('[data-testid="foot-nodes"]').text()).toContain('4')
    expect(wrapper.get('[data-testid="foot-nodes-state"]').text()).toContain('3')
    expect(wrapper.get('[data-testid="foot-nodes-state"]').text()).toContain('1')
    expect(wrapper.get('[data-testid="foot-version"]').text()).toContain('1.2.3')
  })

  it('drops the old runtime / data-dir / local-mode lines', () => {
    const wrapper = mountNav()
    const text = wrapper.get('.side-foot').text()
    expect(text).not.toContain('Runtime')
    expect(text).not.toContain('数据')
    expect(text).not.toContain('本地模式')
    expect(text).not.toContain('/var/lib')
  })

  it('renders zero counts and a placeholder version for empty/unknown data', () => {
    const wrapper = mountNav({
      summary: { leaders: { total: 0, working: 0, idle: 0 }, nodes: { total: 0, online: 0, offline: 0 } },
      version: '',
    })
    expect(wrapper.get('[data-testid="foot-leaders"]').text()).toContain('0')
    expect(wrapper.get('[data-testid="foot-nodes"]').text()).toContain('0')
    expect(wrapper.get('[data-testid="foot-version"]').text()).toContain('v')
  })
})
