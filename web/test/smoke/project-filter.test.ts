import { nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import DesktopProjectPage from '../../src/components/project/DesktopProjectPage.vue'
import MobileProjectPage from '../../src/components/project/MobileProjectPage.vue'
import RequirementFilterBar from '../../src/components/project/RequirementFilterBar.vue'
import {
  DEFAULT_REQUIREMENT_FILTER,
  filterRequirements,
  requirementFilterEmptyText,
} from '../../src/lib/projectFilter'
import type { Requirement } from '../../src/api/types'
import type { Route } from '../../src/types'
import { useAgentsStore } from '../../src/stores/agents'
import { useProjectsStore } from '../../src/stores/projects'

function jsonResponse(status: number, payload: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(payload),
  } as unknown as Response
}

function requirement(id: string, status: string, title = `需求 ${id}`, extra: Partial<Requirement> = {}): Requirement {
  return {
    id,
    projectId: 'proj_1',
    title,
    goal: '目标',
    acceptance: '验收',
    constraints: '',
    status,
    acceptanceRound: status === 'accepted' ? 1 : 0,
    ...extra,
  }
}

const ALL_REQUIREMENTS: Requirement[] = [
  requirement('req_open', 'open', '进行中的需求'),
  requirement('req_accepting', 'accepting', '无负责人的待验收需求', { ownerAgentId: undefined, ownerStatus: 'none' }),
  requirement('req_accepted', 'accepted', '已验收的历史需求'),
  requirement('req_cancelled', 'cancelled', '已取消的历史需求'),
]

function makeRouter() {
  const page = { template: '<div />' }
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/projects/:id', name: 'project', component: page },
      { path: '/projects/:id/requirement/:requirementId', name: 'project-requirement', component: page },
      { path: '/projects/:id/knowledge/:fileId?', name: 'project-knowledge', component: page },
      { path: '/projects/:id/settings', name: 'project-settings', component: page },
    ],
  })
}

async function mountPage(
  component: typeof DesktopProjectPage | typeof MobileProjectPage,
  requirements: Requirement[],
) {
  const project = { id: 'proj_1', name: '筛选测试项目', status: 'active' }
  const projects = useProjectsStore()
  projects.projects = [project]
  projects.loaded = true
  projects.details = {
    proj_1: {
      project,
      requirements,
    },
  }
  const agents = useAgentsStore()
  agents.loaded = true
  agents.agents = []

  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    if (init?.method && init.method !== 'GET') {
      return jsonResponse(405, { ok: false, error: { code: 'BAD_METHOD', message: 'unit test blocks writes' } })
    }
    if (url.includes('/projects/proj_1/knowledge/tree')) {
      return jsonResponse(200, { ok: true, data: { projectId: 'proj_1', files: [] } })
    }
    if (url.includes('/requirements/')) {
      const id = url.split('/requirements/')[1]?.split('?')[0] ?? ''
      const found = ALL_REQUIREMENTS.concat(requirements).find((item) => item.id === id)
      if (found) return jsonResponse(200, { ok: true, data: { requirement: found, tasks: [] } })
    }
    return jsonResponse(200, { ok: true, data: {} })
  })
  vi.stubGlobal('fetch', fetchMock)

  const router = makeRouter()
  await router.push('/projects/proj_1')
  await router.isReady()

  const route: Route = { name: 'project', projectId: 'proj_1' }
  const wrapper = mount(component, {
    props: { route, mobile: component === MobileProjectPage, onNavigate: vi.fn() },
    global: { plugins: [router] },
    attachTo: document.body,
  })
  await flushPromises()
  await nextTick()
  return { wrapper, fetchMock }
}

function rowIds(wrapper: ReturnType<typeof mount>, testId: string): string[] {
  return wrapper.findAll(`[data-testid="${testId}"]`).map((node) => node.attributes('data-requirement-id') ?? '')
}

describe('projectFilter (pure view filter)', () => {
  it('defaults to open + accepting and keeps ownerless accepting requirements', () => {
    expect(DEFAULT_REQUIREMENT_FILTER).toBe('active')
    const active = filterRequirements(ALL_REQUIREMENTS, 'active')
    expect(active.map((item) => item.id)).toEqual(['req_open', 'req_accepting'])
    expect(active.some((item) => item.status === 'accepting' && !item.ownerAgentId)).toBe(true)
    // Filtering returns a new array and never mutates the source projection.
    expect(active).not.toBe(ALL_REQUIREMENTS)
    expect(ALL_REQUIREMENTS.map((item) => item.status)).toEqual(['open', 'accepting', 'accepted', 'cancelled'])
  })

  it('maps accepted, cancelled and all views explicitly', () => {
    expect(filterRequirements(ALL_REQUIREMENTS, 'accepted').map((item) => item.id)).toEqual(['req_accepted'])
    expect(filterRequirements(ALL_REQUIREMENTS, 'cancelled').map((item) => item.id)).toEqual(['req_cancelled'])
    expect(filterRequirements(ALL_REQUIREMENTS, 'all').map((item) => item.id)).toEqual([
      'req_open',
      'req_accepting',
      'req_accepted',
      'req_cancelled',
    ])
  })

  it('has distinct empty-state copy for no data and for a filter with no matches', () => {
    expect(requirementFilterEmptyText('active', false)).toBe('还没有需求。')
    expect(requirementFilterEmptyText('active', true)).toBe('当前筛选下没有未完成需求。')
    expect(requirementFilterEmptyText('accepted', true)).toBe('当前筛选下没有已验收需求。')
    expect(requirementFilterEmptyText('cancelled', true)).toBe('当前筛选下没有已取消需求。')
  })
})

describe('RequirementFilterBar.vue', () => {
  it('renders the four compact status options and reports clicks', async () => {
    const wrapper = mount(RequirementFilterBar, {
      props: { modelValue: 'active' as const, fill: true },
    })
    const buttons = wrapper.findAll('button')
    expect(buttons.map((button) => button.text())).toEqual(['未完成', '已验收', '已取消', '全部'])
    expect(wrapper.get('[data-testid="requirement-filter-active"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('[data-testid="requirement-filter-accepted"]').attributes('aria-pressed')).toBe('false')
    expect(wrapper.get('[data-testid="requirement-filter"]').classes()).toContain('requirement-filter--fill')

    await wrapper.get('[data-testid="requirement-filter-accepted"]').trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([['accepted']])
  })
})

describe('desktop project page status filter', () => {
  it('filters the left rail and right list with the same state without mutating data', async () => {
    const { wrapper, fetchMock } = await mountPage(DesktopProjectPage, ALL_REQUIREMENTS)

    // Default: only open + accepting, including the ownerless accepting row.
    expect(rowIds(wrapper, 'requirement-row')).toEqual(['req_open', 'req_accepting'])
    expect(rowIds(wrapper, 'requirement-tree-row')).toEqual(['req_open', 'req_accepting'])
    expect(wrapper.get('[data-testid="requirement-filter-active"]').attributes('aria-pressed')).toBe('true')

    await wrapper.get('[data-testid="requirement-filter-accepted"]').trigger('click')
    await nextTick()
    expect(rowIds(wrapper, 'requirement-row')).toEqual(['req_accepted'])
    expect(rowIds(wrapper, 'requirement-tree-row')).toEqual(['req_accepted'])

    await wrapper.get('[data-testid="requirement-filter-cancelled"]').trigger('click')
    await nextTick()
    expect(rowIds(wrapper, 'requirement-row')).toEqual(['req_cancelled'])
    expect(rowIds(wrapper, 'requirement-tree-row')).toEqual(['req_cancelled'])

    await wrapper.get('[data-testid="requirement-filter-all"]').trigger('click')
    await nextTick()
    expect(rowIds(wrapper, 'requirement-row')).toEqual([
      'req_open',
      'req_accepting',
      'req_accepted',
      'req_cancelled',
    ])
    expect(rowIds(wrapper, 'requirement-tree-row')).toEqual([
      'req_open',
      'req_accepting',
      'req_accepted',
      'req_cancelled',
    ])

    await wrapper.get('[data-testid="requirement-filter-active"]').trigger('click')
    await nextTick()
    expect(rowIds(wrapper, 'requirement-row')).toEqual(['req_open', 'req_accepting'])
    expect(rowIds(wrapper, 'requirement-tree-row')).toEqual(['req_open', 'req_accepting'])

    // View switches never issue a mutating request and never change status data.
    expect(fetchMock.mock.calls.some(([, init]) => Boolean(init?.method && init.method !== 'GET'))).toBe(false)
    expect(useProjectsStore().details.proj_1?.requirements.map((item) => item.status)).toEqual([
      'open',
      'accepting',
      'accepted',
      'cancelled',
    ])
  })

  it('shows a clear filtered empty state with a show-all action', async () => {
    const noAccepted = ALL_REQUIREMENTS.filter((item) => item.status !== 'accepted')
    const { wrapper } = await mountPage(DesktopProjectPage, noAccepted)

    await wrapper.get('[data-testid="requirement-filter-accepted"]').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-testid="requirement-tree"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="requirements-empty"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="requirements-filter-empty"]').text()).toContain('当前筛选下没有已验收需求')
    expect(wrapper.find('[data-testid="rail-filter-empty"]').exists()).toBe(true)

    await wrapper.get('[data-testid="requirements-filter-show-all"]').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-testid="requirements-filter-empty"]').exists()).toBe(false)
    expect(rowIds(wrapper, 'requirement-tree-row')).toEqual(['req_open', 'req_accepting', 'req_cancelled'])
    expect(wrapper.get('[data-testid="requirement-filter-all"]').attributes('aria-pressed')).toBe('true')
  })
})

describe('mobile project page status filter', () => {
  it('uses the same default filter and updates the mobile list on switch', async () => {
    const { wrapper, fetchMock } = await mountPage(MobileProjectPage, ALL_REQUIREMENTS)

    expect(wrapper.find('[data-testid="mobile-requirement-toolbar"]').exists()).toBe(true)
    expect(rowIds(wrapper, 'requirement-row')).toEqual(['req_open', 'req_accepting'])

    await wrapper.get('[data-testid="requirement-filter-accepted"]').trigger('click')
    await nextTick()
    expect(rowIds(wrapper, 'requirement-row')).toEqual(['req_accepted'])

    await wrapper.get('[data-testid="requirement-filter-all"]').trigger('click')
    await nextTick()
    expect(rowIds(wrapper, 'requirement-row')).toEqual([
      'req_open',
      'req_accepting',
      'req_accepted',
      'req_cancelled',
    ])

    await wrapper.get('[data-testid="requirement-filter-active"]').trigger('click')
    await nextTick()
    expect(rowIds(wrapper, 'requirement-row')).toEqual(['req_open', 'req_accepting'])
    expect(fetchMock.mock.calls.some(([, init]) => Boolean(init?.method && init.method !== 'GET'))).toBe(false)
  })
})
