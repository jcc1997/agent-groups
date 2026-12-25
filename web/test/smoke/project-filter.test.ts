import { nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import DesktopProjectPage from '../../src/components/project/DesktopProjectPage.vue'
import MobileProjectPage from '../../src/components/project/MobileProjectPage.vue'
import IssueFilterBar from '../../src/components/project/IssueFilterBar.vue'
import {
  DEFAULT_ISSUE_FILTER,
  filterIssues,
  issueFilterEmptyText,
} from '../../src/lib/projectFilter'
import type { Issue } from '../../src/api/types'
import type { Route } from '../../src/types'
import { useAgentsStore } from '../../src/stores/agents'
import { useEventsStore } from '../../src/stores/events'
import { useProjectsStore } from '../../src/stores/projects'

function jsonResponse(status: number, payload: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(payload),
  } as unknown as Response
}

function issue(id: string, status: string, title = `issue ${id}`, extra: Partial<Issue> = {}): Issue {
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

const ALL_ISSUES: Issue[] = [
  issue('iss_open', 'open', '进行中的 issue'),
  issue('iss_accepting', 'accepting', '无负责人的待验收 issue', { ownerAgentId: undefined, ownerStatus: 'none' }),
  issue('iss_accepted', 'accepted', '已验收的历史 issue'),
  issue('iss_cancelled', 'cancelled', '已取消的历史 issue'),
]

function makeRouter() {
  const page = { template: '<div />' }
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/projects/:id/issues', name: 'project', component: page },
      { path: '/projects/:id/issues/:issueId', name: 'project-issue', component: page },
      { path: '/projects/:id/docs/:path*', name: 'project-knowledge', component: page },
      { path: '/projects/:id/settings', name: 'project-settings', component: page },
    ],
  })
}

async function mountPage(
  component: typeof DesktopProjectPage | typeof MobileProjectPage,
  issues: Issue[],
) {
  const project = { id: 'proj_1', name: '筛选测试项目', status: 'active' }
  const projects = useProjectsStore()
  projects.projects = [project]
  projects.loaded = true
  projects.details = {
    proj_1: {
      project,
      issues,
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
    if (url.includes('/issues/')) {
      const id = url.split('/issues/')[1]?.split('?')[0] ?? ''
      const found = ALL_ISSUES.concat(issues).find((item) => item.id === id)
      if (found) return jsonResponse(200, { ok: true, data: { issue: found, tasks: [] } })
    }
    return jsonResponse(200, { ok: true, data: {} })
  })
  vi.stubGlobal('fetch', fetchMock)

  const router = makeRouter()
  await router.push('/projects/proj_1/issues')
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
  return wrapper.findAll(`[data-testid="${testId}"]`).map((node) => node.attributes('data-issue-id') ?? '')
}

describe('projectFilter (pure view filter)', () => {
  it('defaults to open + accepting and keeps ownerless accepting issues', () => {
    expect(DEFAULT_ISSUE_FILTER).toBe('active')
    const active = filterIssues(ALL_ISSUES, 'active')
    expect(active.map((item) => item.id)).toEqual(['iss_open', 'iss_accepting'])
    expect(active.some((item) => item.status === 'accepting' && !item.ownerAgentId)).toBe(true)
    // Filtering returns a new array and never mutates the source projection.
    expect(active).not.toBe(ALL_ISSUES)
    expect(ALL_ISSUES.map((item) => item.status)).toEqual(['open', 'accepting', 'accepted', 'cancelled'])
  })

  it('maps accepted, cancelled and all views explicitly', () => {
    expect(filterIssues(ALL_ISSUES, 'accepted').map((item) => item.id)).toEqual(['iss_accepted'])
    expect(filterIssues(ALL_ISSUES, 'cancelled').map((item) => item.id)).toEqual(['iss_cancelled'])
    expect(filterIssues(ALL_ISSUES, 'all').map((item) => item.id)).toEqual([
      'iss_open',
      'iss_accepting',
      'iss_accepted',
      'iss_cancelled',
    ])
  })

  it('has distinct empty-state copy for no data and for a filter with no matches', () => {
    expect(issueFilterEmptyText('active', false)).toBe('还没有 issue。')
    expect(issueFilterEmptyText('active', true)).toBe('当前筛选下没有未完成 issue。')
    expect(issueFilterEmptyText('accepted', true)).toBe('当前筛选下没有已验收 issue。')
    expect(issueFilterEmptyText('cancelled', true)).toBe('当前筛选下没有已取消 issue。')
  })
})

describe('IssueFilterBar.vue', () => {
  it('renders the four compact status options and reports clicks', async () => {
    const wrapper = mount(IssueFilterBar, {
      props: { modelValue: 'active' as const, fill: true },
    })
    const buttons = wrapper.findAll('button')
    expect(buttons.map((button) => button.text())).toEqual(['未完成', '已验收', '已取消', '全部'])
    expect(wrapper.get('[data-testid="issue-filter-active"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('[data-testid="issue-filter-accepted"]').attributes('aria-pressed')).toBe('false')
    expect(wrapper.get('[data-testid="issue-filter"]').classes()).toContain('issue-filter--fill')

    await wrapper.get('[data-testid="issue-filter-accepted"]').trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([['accepted']])
  })
})

describe('desktop project page status filter', () => {
  it('filters the left rail and right list with the same state without mutating data', async () => {
    const { wrapper, fetchMock } = await mountPage(DesktopProjectPage, ALL_ISSUES)

    // Default: only open + accepting, including the ownerless accepting row.
    expect(rowIds(wrapper, 'issue-row')).toEqual(['iss_open', 'iss_accepting'])
    expect(rowIds(wrapper, 'issue-tree-row')).toEqual(['iss_open', 'iss_accepting'])
    expect(wrapper.get('[data-testid="issue-filter-active"]').attributes('aria-pressed')).toBe('true')

    await wrapper.get('[data-testid="issue-filter-accepted"]').trigger('click')
    await nextTick()
    expect(rowIds(wrapper, 'issue-row')).toEqual(['iss_accepted'])
    expect(rowIds(wrapper, 'issue-tree-row')).toEqual(['iss_accepted'])

    await wrapper.get('[data-testid="issue-filter-cancelled"]').trigger('click')
    await nextTick()
    expect(rowIds(wrapper, 'issue-row')).toEqual(['iss_cancelled'])
    expect(rowIds(wrapper, 'issue-tree-row')).toEqual(['iss_cancelled'])

    await wrapper.get('[data-testid="issue-filter-all"]').trigger('click')
    await nextTick()
    expect(rowIds(wrapper, 'issue-row')).toEqual([
      'iss_open',
      'iss_accepting',
      'iss_accepted',
      'iss_cancelled',
    ])
    expect(rowIds(wrapper, 'issue-tree-row')).toEqual([
      'iss_open',
      'iss_accepting',
      'iss_accepted',
      'iss_cancelled',
    ])

    await wrapper.get('[data-testid="issue-filter-active"]').trigger('click')
    await nextTick()
    expect(rowIds(wrapper, 'issue-row')).toEqual(['iss_open', 'iss_accepting'])
    expect(rowIds(wrapper, 'issue-tree-row')).toEqual(['iss_open', 'iss_accepting'])

    // View switches never issue a mutating request and never change status data.
    expect(fetchMock.mock.calls.some(([, init]) => Boolean(init?.method && init.method !== 'GET'))).toBe(false)
    expect(useProjectsStore().details.proj_1?.issues.map((item) => item.status)).toEqual([
      'open',
      'accepting',
      'accepted',
      'cancelled',
    ])
  })

  it('shows a clear filtered empty state with a show-all action', async () => {
    const noAccepted = ALL_ISSUES.filter((item) => item.status !== 'accepted')
    const { wrapper } = await mountPage(DesktopProjectPage, noAccepted)

    await wrapper.get('[data-testid="issue-filter-accepted"]').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-testid="issue-tree"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issues-empty"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="issues-filter-empty"]').text()).toContain('当前筛选下没有已验收 issue')
    expect(wrapper.find('[data-testid="rail-filter-empty"]').exists()).toBe(true)

    await wrapper.get('[data-testid="issues-filter-show-all"]').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-testid="issues-filter-empty"]').exists()).toBe(false)
    expect(rowIds(wrapper, 'issue-tree-row')).toEqual(['iss_open', 'iss_accepting', 'iss_cancelled'])
    expect(wrapper.get('[data-testid="issue-filter-all"]').attributes('aria-pressed')).toBe('true')
  })
})

describe('mobile project page status filter', () => {
  it('uses the same default filter and updates the mobile list on switch', async () => {
    const { wrapper, fetchMock } = await mountPage(MobileProjectPage, ALL_ISSUES)

    expect(wrapper.find('[data-testid="mobile-issue-toolbar"]').exists()).toBe(true)
    expect(rowIds(wrapper, 'issue-row')).toEqual(['iss_open', 'iss_accepting'])

    await wrapper.get('[data-testid="issue-filter-accepted"]').trigger('click')
    await nextTick()
    expect(rowIds(wrapper, 'issue-row')).toEqual(['iss_accepted'])

    await wrapper.get('[data-testid="issue-filter-all"]').trigger('click')
    await nextTick()
    expect(rowIds(wrapper, 'issue-row')).toEqual([
      'iss_open',
      'iss_accepting',
      'iss_accepted',
      'iss_cancelled',
    ])

    await wrapper.get('[data-testid="issue-filter-active"]').trigger('click')
    await nextTick()
    expect(rowIds(wrapper, 'issue-row')).toEqual(['iss_open', 'iss_accepting'])
    expect(fetchMock.mock.calls.some(([, init]) => Boolean(init?.method && init.method !== 'GET'))).toBe(false)
  })
})

describe('project page reconnect refresh', () => {
  it('reloads the open project and its knowledge tree when resyncEpoch advances', async () => {
    const { fetchMock } = await mountPage(DesktopProjectPage, ALL_ISSUES)
    const projectsStore = useProjectsStore()
    const loadProject = vi.spyOn(projectsStore, 'loadProject').mockResolvedValue(projectsStore.details.proj_1)
    fetchMock.mockClear()

    useEventsStore().resyncEpoch += 1
    await nextTick()
    await flushPromises()

    expect(loadProject).toHaveBeenCalledWith('proj_1', true)
    expect(fetchMock.mock.calls.some(([url]) => String(url).includes('/projects/proj_1/knowledge/tree'))).toBe(true)
  })
})
