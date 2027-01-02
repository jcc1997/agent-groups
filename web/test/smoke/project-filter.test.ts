import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import IssueFilterBar from '../../src/components/project/IssueFilterBar.vue'
import type { Issue } from '../../src/api/types'
import {
  DEFAULT_ISSUE_LIST_FILTERS,
  ISSUE_FILTER_NONE,
  activeLeaderOptions,
  filterIssuesByFilters,
  hasActiveIssueFilters,
  issueLeaderDisplay,
  issueListStatusLabel,
  issuePriorityLabel,
  issueTaskProgress,
  issueTracksFromPlaybook,
  leaderFilterOptions,
  normalizeIssueFilterPatch,
  parseIssueListFilters,
  sortIssuesForList,
  trackFilterOptions,
  visibleIssuesForList,
  withIssueListFilters,
  withoutIssueListFilters,
  type IssueListFilters,
} from '../../src/lib/issueList'
import { projectIssueCounts } from '../../src/lib/projectShell'
import { useEventsStore } from '../../src/stores/events'
import { useProjectsStore } from '../../src/stores/projects'
import {
  agent,
  createProjectHub,
  flushSse,
  issue,
  mountProjectPage,
  project,
} from './projectTestUtils'

function listIssue(id: string, status: string, extra: Partial<Issue> = {}): Issue {
  return issue(id, status, `issue ${id}`, {
    number: 1,
    priority: 'medium',
    ...extra,
  })
}

function filters(overrides: Partial<IssueListFilters> = {}): IssueListFilters {
  return { ...DEFAULT_ISSUE_LIST_FILTERS, ...overrides }
}

const TRACK_PLAYBOOK = `# Playbook

## Track
- 前端：负责页面
- 后端：负责服务
`

function rowIds(wrapper: Awaited<ReturnType<typeof mountProjectPage>>['wrapper']): string[] {
  return wrapper
    .findAll('[data-testid="issue-row"]')
    .map((node) => node.attributes('data-issue-id') ?? '')
}

describe('issueList pure helpers (URL filters, sort, labels)', () => {
  it('maps legacy statuses onto the issue lifecycle and filters statuses/archive', () => {
    expect(issueListStatusLabel('draft')).toBe('草稿')
    expect(issueListStatusLabel('discussing')).toBe('需求讨论 / 定稿中')
    expect(issueListStatusLabel('ready')).toBe('定稿待做')
    expect(issueListStatusLabel('in_progress')).toBe('进行中')
    expect(issueListStatusLabel('open')).toBe('需求讨论 / 定稿中')
    expect(issueListStatusLabel('accepting')).toBe('进行中')
    expect(issueListStatusLabel('rejected')).toBe('进行中')
    expect(issueListStatusLabel('accepted')).toBe('已完成')
    expect(issueListStatusLabel('closed')).toBe('已完成')
    expect(issueListStatusLabel('cancelled')).toBe('已取消')

    const items = [
      listIssue('draft', 'draft'),
      listIssue('open', 'open'),
      listIssue('accepting', 'accepting'),
      listIssue('rejected', 'rejected'),
      listIssue('closed', 'closed'),
      listIssue('accepted', 'accepted'),
      listIssue('cancelled', 'cancelled'),
      listIssue('archived', 'open', { archivedAt: '2026-12-25T00:00:00Z' }),
    ]
    const ids = (status: IssueListFilters['status']) =>
      filterIssuesByFilters(items, filters({ status })).map((item) => item.id)

    // Default 未完成 = draft/discussing/ready/in_progress; legacy open/accepting/rejected count as live.
    expect(ids('incomplete')).toEqual(['draft', 'open', 'accepting', 'rejected'])
    expect(ids('draft')).toEqual(['draft'])
    expect(ids('discussing')).toEqual(['open'])
    expect(ids('in_progress')).toEqual(['accepting', 'rejected'])
    expect(ids('accepted')).toEqual(['closed', 'accepted'])
    expect(ids('cancelled')).toEqual(['cancelled'])
    expect(ids('archived')).toEqual(['archived'])
    expect(ids('all')).toEqual([
      'draft',
      'open',
      'accepting',
      'rejected',
      'closed',
      'accepted',
      'cancelled',
      'archived',
    ])
  })

  it('ANDs track, leader and priority filters and supports the __none__ sentinel', () => {
    const items = [
      listIssue('a', 'open', { track: '前端', ownerAgentId: 'lead-a', priority: 'high' }),
      listIssue('b', 'open', { track: '后端', ownerAgentId: 'lead-a', priority: 'high' }),
      listIssue('c', 'open', { track: '前端', ownerAgentId: 'lead-b', priority: 'low' }),
      listIssue('d', 'open', { track: '前端', ownerAgentId: 'lead-a', priority: 'low' }),
      listIssue('e', 'draft', { priority: 'medium' }),
      listIssue('f', 'open', { track: '前端', priority: 'high' }),
    ]
    expect(
      filterIssuesByFilters(items, filters({ track: '前端', leader: 'lead-a', priority: 'high' })).map(
        (item) => item.id,
      ),
    ).toEqual(['a'])
    expect(filterIssuesByFilters(items, filters({ track: ISSUE_FILTER_NONE })).map((item) => item.id)).toEqual([
      'e',
    ])
    expect(
      filterIssuesByFilters(items, filters({ leader: ISSUE_FILTER_NONE })).map((item) => item.id),
    ).toEqual(['e', 'f'])
    expect(
      filterIssuesByFilters(items, filters({ track: '不存在', priority: 'high' })).map((item) => item.id),
    ).toEqual([])
  })

  it('sorts pending first, then updatedAt desc, then number asc/id stable without mutating', () => {
    const items = [
      listIssue('old', 'open', { number: 1, updatedAt: '2026-12-26T01:00:00Z' }),
      listIssue('pending-old', 'open', {
        number: 9,
        updatedAt: '2026-12-25T01:00:00Z',
        pendingRequest: { messageId: 'm1' },
      }),
      listIssue('new', 'open', { number: 3, updatedAt: '2026-12-26T02:00:00Z' }),
      listIssue('tie-b', 'open', { number: 2, updatedAt: '2026-12-26T01:00:00Z' }),
      listIssue('tie-a', 'open', { number: 2, updatedAt: '2026-12-26T01:00:00Z' }),
      listIssue('pending-new', 'open', {
        number: 4,
        updatedAt: '2026-12-26T03:00:00Z',
        pendingRequest: { messageId: 'm2' },
      }),
    ]
    const before = items.map((item) => item.id)
    const sorted = sortIssuesForList(items)
    expect(sorted.map((item) => item.id)).toEqual([
      'pending-new',
      'pending-old',
      'new',
      'old',
      'tie-a',
      'tie-b',
    ])
    expect(items.map((item) => item.id)).toEqual(before)
    const ids = (status: IssueListFilters['status']) =>
      visibleIssuesForList(items, filters({ status })).map((item) => item.id)
    expect(ids('incomplete')[0]).toBe('pending-new')
  })

  it('parses/updates URL query safely, preserving unrelated params and defaulting invalid values', () => {
    expect(parseIssueListFilters({})).toEqual(DEFAULT_ISSUE_LIST_FILTERS)
    expect(
      parseIssueListFilters({
        status: 'bogus',
        priority: 'URGENT',
        track: ' 前端 ',
        leader: ['lead-a', 'lead-b'],
      }),
    ).toEqual({
      status: 'incomplete',
      track: '前端',
      leader: 'lead-a',
      priority: '',
      q: '',
    })

    const next = withIssueListFilters(
      { keep: '1', status: 'all', track: 'old', page: ['2'] },
      filters({ status: 'in_progress', track: '前端', priority: 'high' }),
    )
    expect(next).toEqual({ keep: '1', page: ['2'], status: 'in_progress', track: '前端', priority: 'high' })
    expect(withIssueListFilters({ keep: '1', status: 'open' }, filters())).toEqual({ keep: '1' })
    expect(
      withoutIssueListFilters({
        keep: '1',
        status: 'open',
        track: 'x',
        leader: 'y',
        priority: 'high',
      }),
    ).toEqual({ keep: '1' })

    expect(normalizeIssueFilterPatch(filters({ track: '前端' }), 'status', 'accepted')).toEqual(
      filters({ status: 'accepted', track: '前端' }),
    )
    expect(normalizeIssueFilterPatch(filters(), 'status', 'unknown')).toEqual(filters())
    expect(normalizeIssueFilterPatch(filters(), 'priority', 'HIGH')).toEqual(filters({ priority: 'high' }))
    expect(normalizeIssueFilterPatch(filters(), 'priority', 'urgent')).toEqual(filters())
    expect(normalizeIssueFilterPatch(filters(), 'leader', ISSUE_FILTER_NONE)).toEqual(
      filters({ leader: ISSUE_FILTER_NONE }),
    )
    expect(hasActiveIssueFilters(filters())).toBe(false)
    expect(hasActiveIssueFilters(filters({ status: 'all' }))).toBe(true)
    expect(hasActiveIssueFilters(filters({ priority: 'low' }))).toBe(true)
  })

  it('formats priority/task/leader display and builds Track/Leader options', () => {
    expect(issuePriorityLabel('high')).toBe('高')
    expect(issuePriorityLabel('medium')).toBe('中')
    expect(issuePriorityLabel('low')).toBe('低')
    expect(issuePriorityLabel('urgent')).toBe('urgent')
    expect(issuePriorityLabel(undefined)).toBe('—')
    expect(issueTaskProgress({ taskDone: 1, taskTotal: 3 })).toBe('1/3')
    expect(issueTaskProgress({})).toBe('0/0')

    const agents = [
      agent({ id: 'leader-a', name: 'Leader A', role: 'leader' }),
      agent({ id: 'leader-arch', name: 'Archived Leader', role: 'leader', statusRaw: 'archived' }),
      agent({ id: 'niuma-1', name: 'Niuma', role: 'niuma' }),
    ]
    expect(
      issueLeaderDisplay({ ownerAgentId: 'leader-a', ownerName: 'Old name' }, agents).label,
    ).toBe('Leader A')
    expect(issueLeaderDisplay({ ownerName: 'Owner Name' }, agents)).toMatchObject({
      label: 'Owner Name',
      hasOwner: true,
    })
    expect(issueLeaderDisplay({}, agents)).toMatchObject({ label: '未指派', hasOwner: false })

    expect(activeLeaderOptions(agents)).toEqual([{ value: 'leader-a', label: 'Leader A' }])
    const leaderOptions = leaderFilterOptions(
      agents,
      [
        listIssue('x', 'open', { ownerAgentId: 'gone-leader', ownerName: '已离开 Leader' }),
        listIssue('y', 'open', { ownerAgentId: 'leader-arch' }),
      ],
      'query-ghost',
    )
    expect(leaderOptions[0]).toEqual({ value: '', label: '全部 Leader' })
    expect(leaderOptions.map((option) => option.value)).toEqual([
      '',
      'leader-a',
      'gone-leader',
      'leader-arch',
      'query-ghost',
      ISSUE_FILTER_NONE,
    ])
    expect(leaderOptions.find((option) => option.value === 'gone-leader')?.label).toBe('已离开 Leader')
    expect(leaderOptions.at(-1)).toEqual({ value: ISSUE_FILTER_NONE, label: '未指派' })

    expect(issueTracksFromPlaybook(TRACK_PLAYBOOK)).toEqual(['前端', '后端'])
    expect(trackFilterOptions(['前端'], '未定义').map((option) => option.value)).toEqual([
      '',
      '前端',
      '未定义',
      ISSUE_FILTER_NONE,
    ])
  })

  it('rail counts split total/in-progress/unhandled/leaders and keep the pendingRequest projection (153)', () => {
    const counts = projectIssueCounts([
      listIssue('a', 'draft', { pendingRequest: { messageId: 'm1' }, ownerAgentId: 'leader-a' }),
      listIssue('b', 'open', { ownerAgentId: 'leader-a' }),
      listIssue('c', 'accepting', { ownerAgentId: 'leader-b' }),
      listIssue('d', 'accepted', { pendingRequest: { messageId: 'm2' } }),
      listIssue('e', 'cancelled', { ownerAgentId: 'leader-c' }),
      listIssue('f', 'open', { archivedAt: '2026-12-25T00:00:00Z', ownerAgentId: 'leader-d' }),
    ])
    expect(counts).toEqual({
      total: 5,
      active: 2,
      unhandled: 1,
      pendingApproval: 2,
      leaders: 3,
    })
  })
})

describe('IssueFilterBar.vue', () => {
  it('renders URL filter controls and emits change/clear events', async () => {
    const wrapper = mount(IssueFilterBar, {
      props: {
        filters: filters({ track: '未定义' }),
        tracks: ['前端', '后端'],
        leaders: [
          { value: '', label: '全部 Leader' },
          { value: 'leader-a', label: 'Leader A' },
          { value: ISSUE_FILTER_NONE, label: '未指派' },
        ],
      },
    })
    expect(wrapper.get('[data-testid="issue-filter"]').attributes('aria-label')).toBe('筛选 issue')
    expect(
      Array.from(
        (wrapper.get('[data-testid="issue-filter-status"]').element as HTMLSelectElement).options,
      ).map((option) => [option.value, option.text]),
    ).toEqual([
      ['incomplete', '未完成'],
      ['draft', '草稿'],
      ['discussing', '需求讨论 / 定稿中'],
      ['ready', '定稿待做'],
      ['in_progress', '进行中'],
      ['accepted', '已完成'],
      ['cancelled', '已取消'],
      ['archived', '已归档'],
      ['all', '全部'],
    ])
    expect(
      Array.from(
        (wrapper.get('[data-testid="issue-filter-track"]').element as HTMLSelectElement).options,
      ).map((option) => option.value),
    ).toEqual(['', '前端', '后端', '未定义', ISSUE_FILTER_NONE])
    expect(
      Array.from(
        (wrapper.get('[data-testid="issue-filter-leader"]').element as HTMLSelectElement).options,
      ).map((option) => option.value),
    ).toEqual(['', 'leader-a', ISSUE_FILTER_NONE])
    expect(
      Array.from(
        (wrapper.get('[data-testid="issue-filter-priority"]').element as HTMLSelectElement).options,
      ).map((option) => option.value),
    ).toEqual(['', 'high', 'medium', 'low'])

    await wrapper.get('[data-testid="issue-filter-status"]').setValue('all')
    await wrapper.get('[data-testid="issue-filter-track"]').setValue('前端')
    await wrapper.get('[data-testid="issue-filter-leader"]').setValue('leader-a')
    await wrapper.get('[data-testid="issue-filter-priority"]').setValue('high')
    expect(wrapper.emitted('change')).toEqual([
      ['status', 'all'],
      ['track', '前端'],
      ['leader', 'leader-a'],
      ['priority', 'high'],
    ])
    await wrapper.get('[data-testid="issue-filter-clear"]').trigger('click')
    expect(wrapper.emitted('clear')).toHaveLength(1)
  })
})

describe('desktop project issue list URL filters', () => {
  const PROJECT = project({ id: 'proj-1', name: '筛选测试项目', playbook: TRACK_PLAYBOOK })
  const AGENTS = [
    agent({ id: 'leader-a', name: 'Leader A' }),
    agent({ id: 'leader-b', name: 'Leader B' }),
    agent({ id: 'leader-arch', name: 'Archived Leader', statusRaw: 'archived' }),
  ]
  const ISSUES: Issue[] = [
    listIssue('iss-draft', 'draft', {
      number: 1,
      title: '草稿前端',
      track: '前端',
      ownerAgentId: 'leader-a',
      priority: 'high',
      updatedAt: '2026-12-26T01:00:00Z',
    }),
    listIssue('iss-open', 'open', {
      number: 2,
      title: '进行中前端',
      track: '前端',
      ownerAgentId: 'leader-b',
      priority: 'low',
      updatedAt: '2026-12-26T02:00:00Z',
    }),
    listIssue('iss-accepting', 'accepting', {
      number: 3,
      title: '旧待验收后端',
      track: '后端',
      ownerAgentId: 'leader-a',
      priority: 'medium',
      updatedAt: '2026-12-25T02:00:00Z',
    }),
    listIssue('iss-accepted', 'accepted', {
      number: 4,
      title: '已完成前端',
      track: '前端',
      priority: 'medium',
      updatedAt: '2026-12-24T02:00:00Z',
    }),
    listIssue('iss-cancelled', 'cancelled', {
      number: 5,
      title: '已取消后端',
      track: '后端',
      priority: 'high',
      updatedAt: '2026-12-23T02:00:00Z',
    }),
    listIssue('iss-archived', 'open', {
      number: 6,
      title: '已归档前端',
      track: '前端',
      ownerAgentId: 'leader-a',
      priority: 'high',
      updatedAt: '2026-12-22T02:00:00Z',
      archivedAt: '2026-12-22T03:00:00Z',
    }),
  ]

  function hubFor(issues: Issue[] = ISSUES, projects = [PROJECT]) {
    return createProjectHub({
      projects,
      issues: { 'proj-1': issues },
      agents: AGENTS,
    })
  }

  it('defaults to incomplete and keeps every filter in the URL (replace, preserve other query)', async () => {
    const hub = hubFor()
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues?keep=1', hub)
    // The project page has no middle project rail; the list lives at /projects.
    expect(wrapper.find('[data-testid="project-rail"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="project-back-to-list"]').exists()).toBe(true)
    expect(rowIds(wrapper)).toEqual(['iss-open', 'iss-draft', 'iss-accepting'])
    const statusSelect = wrapper.get('[data-testid="issue-filter-status"]')
    expect((statusSelect.element as HTMLSelectElement).value).toBe('incomplete')

    await statusSelect.setValue('discussing')
    await flushPromises()
    await nextTick()
    expect(router.currentRoute.value.query).toEqual({ keep: '1', status: 'discussing' })
    expect(rowIds(wrapper)).toEqual(['iss-open'])

    await wrapper.get('[data-testid="issue-filter-status"]').setValue('accepted')
    await flushPromises()
    await nextTick()
    expect(router.currentRoute.value.query).toEqual({ keep: '1', status: 'accepted' })
    expect(rowIds(wrapper)).toEqual(['iss-accepted'])

    await wrapper.get('[data-testid="issue-filter-status"]').setValue('cancelled')
    await flushPromises()
    await nextTick()
    expect(rowIds(wrapper)).toEqual(['iss-cancelled'])

    await wrapper.get('[data-testid="issue-filter-status"]').setValue('archived')
    await flushPromises()
    await nextTick()
    expect(router.currentRoute.value.query).toEqual({ keep: '1', status: 'archived' })
    expect(rowIds(wrapper)).toEqual(['iss-archived'])
    expect(wrapper.get('[data-testid="issue-row-archived"]').text()).toBe('已归档')

    await wrapper.get('[data-testid="issue-filter-status"]').setValue('all')
    await flushPromises()
    await nextTick()
    expect(router.currentRoute.value.query).toEqual({ keep: '1', status: 'all' })
    expect(rowIds(wrapper)).toHaveLength(6)

    await wrapper.get('[data-testid="issue-filter-status"]').setValue('draft')
    await flushPromises()
    await nextTick()
    expect(rowIds(wrapper)).toEqual(['iss-draft'])

    // View-only: switching filters never issues a write request or mutates source data.
    expect(hub.writes()).toEqual([])
    expect(useProjectsStore().details['proj-1']?.issues.map((item) => item.status)).toEqual([
      'draft',
      'open',
      'accepting',
      'accepted',
      'cancelled',
      'open',
    ])
  })

  it('applies ?track= deep links, combines AND filters, restores initial query and clears', async () => {
    const hub = hubFor()
    const { wrapper, router } = await mountProjectPage(
      `/projects/proj-1/issues?track=${encodeURIComponent('前端')}&status=all&leader=leader-a&priority=high`,
      hub,
    )
    expect((wrapper.get('[data-testid="issue-filter-track"]').element as HTMLSelectElement).value).toBe('前端')
    expect((wrapper.get('[data-testid="issue-filter-status"]').element as HTMLSelectElement).value).toBe('all')
    expect((wrapper.get('[data-testid="issue-filter-leader"]').element as HTMLSelectElement).value).toBe('leader-a')
    expect((wrapper.get('[data-testid="issue-filter-priority"]').element as HTMLSelectElement).value).toBe('high')
    expect(rowIds(wrapper)).toEqual(['iss-draft', 'iss-archived'])

    await wrapper.get('[data-testid="issue-filter-priority"]').setValue('low')
    await flushPromises()
    await nextTick()
    expect(router.currentRoute.value.query).toEqual({
      track: '前端',
      status: 'all',
      leader: 'leader-a',
      priority: 'low',
    })
    expect(rowIds(wrapper)).toEqual([])

    await wrapper.get('[data-testid="issue-filter-clear"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(router.currentRoute.value.query).toEqual({})
    expect((wrapper.get('[data-testid="issue-filter-status"]').element as HTMLSelectElement).value).toBe('incomplete')
    expect((wrapper.get('[data-testid="issue-filter-track"]').element as HTMLSelectElement).value).toBe('')
    expect((wrapper.get('[data-testid="issue-filter-leader"]').element as HTMLSelectElement).value).toBe('')
    expect((wrapper.get('[data-testid="issue-filter-priority"]').element as HTMLSelectElement).value).toBe('')
    expect(rowIds(wrapper)).toEqual(['iss-open', 'iss-draft', 'iss-accepting'])
  })

  it('supports __none__ Filter None for Track and Leader and avoids hidden archived matches', async () => {
    const hub = hubFor()
    const { wrapper, router } = await mountProjectPage(
      '/projects/proj-1/issues?status=all&leader=__none__',
      hub,
    )
    expect(rowIds(wrapper)).toEqual(['iss-accepted', 'iss-cancelled'])
    expect((wrapper.get('[data-testid="issue-filter-leader"]').element as HTMLSelectElement).value).toBe(
      '__none__',
    )

    await wrapper.get('[data-testid="issue-filter-leader"]').setValue('')
    await wrapper.get('[data-testid="issue-filter-track"]').setValue('__none__')
    await flushPromises()
    await nextTick()
    expect(router.currentRoute.value.query).toEqual({ status: 'all', track: '__none__' })
    expect(rowIds(wrapper)).toEqual([])
  })

  it('handles invalid/unknown query values safely without rewriting the URL', async () => {
    const hub = hubFor()
    const { wrapper, router } = await mountProjectPage(
      '/projects/proj-1/issues?status=madeup&priority=urgent&view=weird',
      hub,
    )
    expect((wrapper.get('[data-testid="issue-filter-status"]').element as HTMLSelectElement).value).toBe('incomplete')
    expect((wrapper.get('[data-testid="issue-filter-priority"]').element as HTMLSelectElement).value).toBe('')
    expect(rowIds(wrapper)).toEqual(['iss-open', 'iss-draft', 'iss-accepting'])
    expect(router.currentRoute.value.query).toEqual({
      status: 'madeup',
      priority: 'urgent',
      view: 'weird',
    })

    // A ghost leader id is a valid exact match; it simply matches nothing (filtered empty state).
    const ghost = await mountProjectPage('/projects/proj-1/issues?leader=ghost-leader&keep=1', hubFor())
    expect(rowIds(ghost.wrapper)).toEqual([])
    expect(ghost.wrapper.find('[data-testid="issues-filter-empty"]').exists()).toBe(true)
    expect(ghost.router.currentRoute.value.query).toEqual({ leader: 'ghost-leader', keep: '1' })
  })

  it('loads Track options from project.playbook or falls back to GET playbook without blocking when empty', async () => {
    const noEmbedded = project({ id: 'proj-1', name: '无内嵌 Playbook' })
    const hub = createProjectHub({
      projects: [noEmbedded],
      issues: {
        'proj-1': [
          listIssue('front', 'open', { title: '前端 issue', track: '前端', number: 1 }),
          listIssue('back', 'open', { title: '后端 issue', track: '后端', number: 2 }),
        ],
      },
      agents: AGENTS,
      playbooks: { 'proj-1': { content: TRACK_PLAYBOOK } },
    })
    const { wrapper } = await mountProjectPage(
      `/projects/proj-1/issues?track=${encodeURIComponent('后端')}`,
      hub,
    )
    await flushPromises()
    await nextTick()
    expect(
      hub.calls.some((call) => call.method === 'GET' && call.path === '/api/v1/projects/proj-1/playbook'),
    ).toBe(true)
    expect(
      Array.from(
        (wrapper.get('[data-testid="issue-filter-track"]').element as HTMLSelectElement).options,
      ).map((option) => option.value),
    ).toEqual(['', '前端', '后端', ISSUE_FILTER_NONE])
    expect(rowIds(wrapper)).toEqual(['back'])
  })

  it('keeps the Track filter usable when no playbook exists anywhere (404 fallback)', async () => {
    const emptyHub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '无 Playbook 项目' })],
      issues: {
        'proj-1': [listIssue('only', 'open', { title: '普通 issue', number: 1 })],
      },
      agents: AGENTS,
    })
    const baseFetch = emptyHub.fetchMock.getMockImplementation() as (
      input: RequestInfo | URL,
      init?: RequestInit,
    ) => Promise<Response>
    emptyHub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if ((init?.method ?? 'GET') === 'GET' && url.includes('/projects/proj-1/playbook')) {
        return {
          ok: false,
          status: 404,
          text: async () =>
            JSON.stringify({ ok: false, error: { code: 'NOT_FOUND', message: 'no playbook' } }),
        } as unknown as Response
      }
      return baseFetch(input, init)
    })
    const plain = await mountProjectPage('/projects/proj-1/issues', emptyHub)
    await flushSse()
    expect(rowIds(plain.wrapper)).toEqual(['only'])
    expect(
      Array.from(
        (plain.wrapper.get('[data-testid="issue-filter-track"]').element as HTMLSelectElement).options,
      ).map((option) => option.value),
    ).toEqual(['', ISSUE_FILTER_NONE])
  })

  it('reloads project and knowledge on reconnect resync without resetting URL filters', async () => {
    const hub = hubFor()
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues?status=all&track=前端', hub)
    expect(rowIds(wrapper)).toEqual(['iss-open', 'iss-draft', 'iss-accepted', 'iss-archived'])

    hub.issues['proj-1']!.find((item) => item.id === 'iss-draft')!.title = '重连后更新'
    const projectsStore = useProjectsStore()
    const loadProject = vi.spyOn(projectsStore, 'loadProject')
    useEventsStore().resyncEpoch += 1
    await flushSse()

    expect(loadProject).toHaveBeenCalledWith('proj-1', true)
    expect(
      hub.calls.some((call) => call.method === 'GET' && call.path === '/api/v1/projects/proj-1/knowledge/tree'),
    ).toBe(true)
    expect(router.currentRoute.value.query).toEqual({ status: 'all', track: '前端' })
    expect(wrapper.findAll('[data-testid="issue-row-title"]').map((node) => node.text())).toContain(
      '重连后更新',
    )
  })

  it('reloads cached project detail when returning after issue updates happened on another route', async () => {
    const hub = createProjectHub({
      projects: [PROJECT],
      issues: { 'proj-1': [] },
      agents: AGENTS,
    })
    const first = await mountProjectPage('/projects/proj-1/issues', hub)
    expect(rowIds(first.wrapper)).toEqual([])
    first.wrapper.unmount()

    // CoS creates the issues while the Boss is on another route (no project
    // workspace mounted): only the global SSE activity marker arrives.
    hub.issues['proj-1']!.push(
      listIssue('iss-new-1', 'draft', { number: 1, title: '断网也能记账' }),
      listIssue('iss-new-2', 'draft', { number: 2, title: '同步不重复' }),
    )
    useProjectsStore().applyIssueActivity(
      { projectId: 'proj-1', issueId: 'iss-new-1', action: 'create' },
      'issue',
    )

    const second = await mountProjectPage('/projects/proj-1/issues', hub)
    await flushSse()
    expect(rowIds(second.wrapper)).toEqual(['iss-new-1', 'iss-new-2'])
    expect(second.wrapper.findAll('[data-testid="issue-row-title"]').map((node) => node.text())).toEqual(
      ['断网也能记账', '同步不重复'],
    )
  })
})
