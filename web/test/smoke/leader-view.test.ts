import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { Agent, AgentStatus } from '../../src/api/types'
import { buildLeaderViews, isArchivedAgent, resolveActiveLeaderId } from '../../src/lib/leaderView'
import DesktopLeaderIndex from '../../src/components/leader/DesktopLeaderIndex.vue'

function makeAgent(id: string, role: string, statusRaw: string, status: AgentStatus = 'idle'): Agent {
  return {
    id,
    name: id.toUpperCase(),
    role,
    runtime: 'dsh',
    status,
    statusRaw,
  }
}

const active = makeAgent('active-leader', 'leader', 'idle')
const archived = makeAgent('archived-leader', 'leader', 'archived', 'stopped')
const stopped = makeAgent('stopped-leader', 'leader', 'stopped', 'stopped')
const niuma = makeAgent('niuma-1', 'niuma', 'idle')
const cos = makeAgent('cos', 'cos', 'idle')

describe('buildLeaderViews archived filter', () => {
  it('hides archived leaders by default but keeps active/stopped ones', () => {
    const views = buildLeaderViews([active, archived, stopped, niuma, cos])
    expect(views.map((view) => view.id)).toEqual(['active-leader', 'stopped-leader'])
  })

  it('includes archived leaders on request (with an archived marker) and still excludes niuma/cos', () => {
    const views = buildLeaderViews([active, archived, niuma, cos], [], {}, { includeArchived: true })
    expect(views.map((view) => view.id)).toEqual(['active-leader', 'archived-leader'])
    expect(views[0].archived).toBe(false)
    expect(views[1].archived).toBe(true)
  })

  it('treats only statusRaw=archived as archived, case-insensitively', () => {
    expect(isArchivedAgent({ statusRaw: 'archived' })).toBe(true)
    expect(isArchivedAgent({ statusRaw: 'Archived' })).toBe(true)
    expect(isArchivedAgent({ statusRaw: 'stopped' })).toBe(false)
    expect(isArchivedAgent({ statusRaw: 'idle' })).toBe(false)
    expect(isArchivedAgent({ statusRaw: '' })).toBe(false)
  })
})

describe('resolveActiveLeaderId', () => {
  const rows = buildLeaderViews([active, stopped])

  it('keeps an explicit route leader even when the row list hides it', () => {
    // The e2e regression: the open leader is archived, so it leaves the rows;
    // the selection must not silently fall back to another agent.
    expect(resolveActiveLeaderId(rows, 'active-leader', 'archived-leader')).toBe('archived-leader')
    expect(resolveActiveLeaderId([], '', 'archived-leader')).toBe('archived-leader')
  })

  it('keeps the current selection while it is visible', () => {
    expect(resolveActiveLeaderId(rows, 'stopped-leader')).toBe('stopped-leader')
  })

  it('falls back to the first row only without a route id', () => {
    expect(resolveActiveLeaderId(rows, 'archived-leader')).toBe('active-leader')
    expect(resolveActiveLeaderId(rows, '')).toBe('active-leader')
    expect(resolveActiveLeaderId([], '')).toBe('')
  })
})

describe('leader index archived toggle', () => {
  const archivedView = buildLeaderViews([archived], [], {}, { includeArchived: true })[0]

  const baseProps = () => ({
    leaders: [archivedView],
    leaderSites: {},
    cos: null,
    activeId: '',
    showArchived: false,
    archivedCount: 1,
    onToggleArchived: vi.fn(),
    onSelect: vi.fn(),
    onSelectCoS: vi.fn(),
    onCreateCoS: vi.fn(),
  })

  function mountDesktop(props: Record<string, unknown>) {
    return mount(DesktopLeaderIndex, {
      props: { ...props, onClickIndex: vi.fn(), onFocusList: vi.fn(), onPointerDown: vi.fn() },
    })
  }

  it('desktop: renders the toggle and toggles on click', async () => {
    const props = baseProps()
    const wrapper = mountDesktop(props)
    const toggle = wrapper.get('[data-testid="leader-toggle-archived"]')
    expect(toggle.text()).toBe('显示已归档 (1)')
    await toggle.trigger('click')
    expect(props.onToggleArchived).toHaveBeenCalledTimes(1)
  })

  it('desktop: marks archived rows only while the archived filter is on', async () => {
    const wrapper = mountDesktop(baseProps())
    expect(wrapper.find('[data-testid="leader-archived"]').exists()).toBe(false)
    await wrapper.setProps({ showArchived: true })
    expect(wrapper.get('[data-testid="leader-archived"]').text()).toBe('已归档')
  })

  it('desktop: renders the toggle in its "hide" state and archived badge', () => {
    const wrapper = mountDesktop({ ...baseProps(), showArchived: true })
    expect(wrapper.get('[data-testid="leader-toggle-archived"]').text()).toBe('隐藏已归档')
    expect(wrapper.get('[data-testid="leader-archived"]').text()).toBe('已归档')
  })

  it('hides the toggle when there is nothing archived', () => {
    const wrapper = mountDesktop({
      ...baseProps(),
      leaders: [buildLeaderViews([active])[0]],
      archivedCount: 0,
    })
    expect(wrapper.find('[data-testid="leader-toggle-archived"]').exists()).toBe(false)
  })
})

describe('leader index collapsed rail', () => {
  function mountCollapsed(overrides: Record<string, unknown> = {}) {
    const onSearchExpand = vi.fn()
    const wrapper = mount(DesktopLeaderIndex, {
      props: {
        leaders: buildLeaderViews([active, stopped]),
        activeId: '',
        collapsed: true,
        onSearchExpand,
        onClickIndex: vi.fn(),
        onFocusList: vi.fn(),
        onPointerDown: vi.fn(),
        ...overrides,
      },
    })
    return { wrapper, onSearchExpand }
  }

  it('shows the room name under each avatar and only the search icon', async () => {
    const { wrapper, onSearchExpand } = mountCollapsed()
    expect(wrapper.findAll('[data-testid="leader-row"] .leader-rail-name').map((n) => n.text())).toEqual([
      'ACTIVE-LEADER',
      'STOPPED-LEADER',
    ])
    expect(wrapper.find('[data-testid="leader-search"]').exists()).toBe(false)
    const icon = wrapper.get('[data-testid="leader-search-expand"]')
    expect(icon.attributes('aria-label')).toBe('搜索房间')
    await icon.trigger('click')
    expect(onSearchExpand).toHaveBeenCalledTimes(1)
  })

  it('keeps the full search input when the list is expanded', () => {
    const { wrapper } = mountCollapsed({ collapsed: false })
    expect(wrapper.find('[data-testid="leader-search"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="leader-search-expand"]').exists()).toBe(false)
  })
})
