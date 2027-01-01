import fs from 'node:fs'
import path from 'node:path'
import { nextTick } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import type { Issue } from '../../src/api/types'
import {
  DEFAULT_ISSUE_LIST_FILTERS,
  hasActiveIssueFilters,
  matchesIssueFilters,
  matchesIssueSearch,
  normalizeIssueFilterPatch,
  parseIssueListFilters,
  visibleIssuesForList,
  withIssueListFilters,
  withoutIssueListFilters,
  type IssueListFilters,
} from '../../src/lib/issueList'
import { agent, createProjectHub, issue, mountProjectPage, project } from './projectTestUtils'

function searchIssue(id: string, extra: Partial<Issue> = {}): Issue {
  return issue(id, 'in_progress', `issue ${id}`, { number: 1, ...extra })
}

function filters(overrides: Partial<IssueListFilters> = {}): IssueListFilters {
  return { ...DEFAULT_ISSUE_LIST_FILTERS, ...overrides }
}

const items: Issue[] = [
  searchIssue('login', {
    number: 134,
    title: '登录页重构',
    goal: '支持 SSO 单点登录',
    frame: '## 怎样算完成\n- 冒烟用例通过',
    track: '前端',
    ownerAgentId: 'lead-a',
    priority: 'high',
  }),
  searchIssue('billing', {
    number: 7,
    title: '账单导出',
    goal: '按月导出 CSV',
    frame: '## Frame\n- 不影响登录流程',
    track: '后端',
    ownerAgentId: 'lead-b',
    priority: 'low',
  }),
  searchIssue('archived-login', {
    number: 40,
    title: '登录页旧版',
    goal: '已下线',
    frame: '',
    status: 'accepted',
    archivedAt: '2026-12-20T00:00:00Z',
  }),
]

/** Sorted ids so assertions describe the hit set, not the fixed sort order. */
const idsOf = (list: readonly Issue[]) => list.map((item) => item.id).sort()

describe('matchesIssueSearch (#143)', () => {
  it('matches empty query, issue number with or without #, and title/goal/frame substrings', () => {
    const login = items[0]!
    expect(matchesIssueSearch(login, '')).toBe(true)
    expect(matchesIssueSearch(login, '   ')).toBe(true)
    expect(matchesIssueSearch(login, undefined)).toBe(true)

    // #134 and plain 134 both match issue.number.
    expect(matchesIssueSearch(login, '#134')).toBe(true)
    expect(matchesIssueSearch(login, '134')).toBe(true)
    expect(matchesIssueSearch(login, ' #134 ')).toBe(true)
    expect(matchesIssueSearch(login, '#7')).toBe(false)
    expect(matchesIssueSearch(login, '135')).toBe(false)

    // Title / goal / frame substring, case-insensitive.
    expect(matchesIssueSearch(login, '登录页')).toBe(true)
    expect(matchesIssueSearch(login, 'sso')).toBe(true)
    expect(matchesIssueSearch(login, '冒烟用例')).toBe(true)
    expect(matchesIssueSearch(login, '账单')).toBe(false)
  })

  it('does not treat the legacy number default 0 as a searchable issue number', () => {
    const legacy = searchIssue('legacy', { number: 0 })
    expect(matchesIssueSearch(legacy, '0')).toBe(false)
    expect(matchesIssueSearch(legacy, '#0')).toBe(false)
    expect(matchesIssueSearch(legacy, 'legacy')).toBe(true)
  })

  it('ANDs the search term with status, track, leader and priority filters', () => {
    const query = filters({ q: '登录', track: '前端', leader: 'lead-a', priority: 'high' })
    expect(idsOf(visibleIssuesForList(items, query))).toEqual(['login'])
    // Any single conflicting filter drops the hit.
    expect(idsOf(visibleIssuesForList(items, { ...query, q: '账单' }))).toEqual([])
    expect(idsOf(visibleIssuesForList(items, { ...query, track: '后端' }))).toEqual([])
    expect(idsOf(visibleIssuesForList(items, { ...query, leader: 'lead-b' }))).toEqual([])
    expect(idsOf(visibleIssuesForList(items, { ...query, priority: 'low' }))).toEqual([])
    // q alone hits both live matches, not the archived one.
    expect(idsOf(visibleIssuesForList(items, filters({ q: '登录' })))).toEqual(['billing', 'login'])
    expect(matchesIssueFilters(items[1]!, filters({ q: '登录' }))).toBe(true)
    expect(matchesIssueFilters(items[2]!, filters({ q: '登录' }))).toBe(false)
  })

  it('follows the status archive semantics: default incomplete excludes archived hits, archived/all include them', () => {
    // Default status=incomplete never matches an archived issue, even when the term hits.
    expect(idsOf(visibleIssuesForList(items, filters({ q: '登录' })))).not.toContain('archived-login')
    expect(idsOf(visibleIssuesForList(items, filters({ q: '登录', status: 'incomplete' })))).toEqual([
      'billing',
      'login',
    ])
    expect(idsOf(visibleIssuesForList(items, filters({ q: '登录', status: 'archived' })))).toEqual([
      'archived-login',
    ])
    expect(idsOf(visibleIssuesForList(items, filters({ q: '登录', status: 'all' })))).toEqual([
      'archived-login',
      'billing',
      'login',
    ])
    // A non-matching term stays empty for archived/all too.
    expect(idsOf(visibleIssuesForList(items, filters({ q: '不存在的词', status: 'all' })))).toEqual([])
  })
})

describe('issue search URL state (#143)', () => {
  it('parses q from the URL query, trimmed, and defaults to empty', () => {
    expect(parseIssueListFilters({}).q).toBe('')
    expect(parseIssueListFilters({ q: '  登录 ' }).q).toBe('登录')
    expect(parseIssueListFilters({ q: ['#134', 'other'] }).q).toBe('#134')
    expect(parseIssueListFilters({ q: '   ' }).q).toBe('')
  })

  it('writes q only when non-blank, round-trips, and clears on without', () => {
    const written = withIssueListFilters(
      { keep: '1', q: 'stale' },
      filters({ q: '  登录 ' }),
    )
    expect(written).toEqual({ keep: '1', q: '登录' })
    expect(parseIssueListFilters(written)).toEqual(filters({ q: '登录' }))

    expect(withIssueListFilters({ keep: '1', q: 'stale' }, filters({ q: '   ' }))).toEqual({ keep: '1' })
    expect(withoutIssueListFilters({ keep: '1', q: '登录', status: 'all' })).toEqual({ keep: '1' })
  })

  it('counts q as an active filter and keeps the raw store value in normalizeIssueFilterPatch', () => {
    expect(hasActiveIssueFilters(filters())).toBe(false)
    expect(hasActiveIssueFilters(filters({ q: '   ' }))).toBe(false)
    expect(hasActiveIssueFilters(filters({ q: '登录' }))).toBe(true)

    expect(normalizeIssueFilterPatch(filters({ priority: 'high' }), 'q', '  登录 ')).toEqual(
      filters({ priority: 'high', q: '  登录 ' }),
    )
    expect(normalizeIssueFilterPatch(filters({ q: '登录' }), 'q', '')).toEqual(filters({ q: '' }))
  })
})

const SEARCH_PLAYBOOK = `# Playbook

## Track
- 前端：负责页面
- 后端：负责服务
`

function searchHub() {
  return createProjectHub({
    projects: [project({ id: 'proj-1', name: '项目一', playbook: SEARCH_PLAYBOOK })],
    issues: {
      'proj-1': [
        issue('iss-134', 'in_progress', '登录页重构', {
          projectId: 'proj-1',
          number: 134,
          goal: '支持 SSO 登录',
          track: '前端',
          ownerAgentId: 'leader-a',
          priority: 'high',
          updatedAt: '2026-12-26T02:00:00Z',
        }),
        issue('iss-7', 'in_progress', '账单导出', {
          projectId: 'proj-1',
          number: 7,
          goal: '按月导出 CSV',
          track: '后端',
          ownerAgentId: 'leader-b',
          priority: 'low',
          updatedAt: '2026-12-26T01:00:00Z',
        }),
      ],
    },
    agents: [
      agent({ id: 'leader-a', name: 'Leader A', role: 'leader' }),
      agent({ id: 'leader-b', name: 'Leader B', role: 'leader' }),
    ],
  })
}

type Page = Awaited<ReturnType<typeof mountProjectPage>>['wrapper']

function rowIds(wrapper: Page): string[] {
  return wrapper
    .findAll('[data-testid="issue-row"]')
    .map((node) => node.attributes('data-issue-id') ?? '')
}

async function settle(): Promise<void> {
  await flushPromises()
  await nextTick()
}

describe('issue list search UI (#143 T2)', () => {
  it('renders the search box, filters rows by number/title, and clears back to the full list', async () => {
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues', searchHub())
    const input = wrapper.get('[data-testid="issue-list-search"]')
    expect(input.attributes('placeholder')).toContain('搜索 issue')
    expect(rowIds(wrapper)).toEqual(['iss-134', 'iss-7'])
    expect(wrapper.find('[data-testid="issue-list-search-clear"]').exists()).toBe(false)

    await input.setValue('#134')
    await settle()
    expect(rowIds(wrapper)).toEqual(['iss-134'])
    expect(router.currentRoute.value.query.q).toBe('#134')
    expect(wrapper.get('[data-testid="issue-list-search"]').element).toHaveProperty('value', '#134')

    await wrapper.get('[data-testid="issue-list-search-clear"]').trigger('click')
    await settle()
    expect(router.currentRoute.value.query.q).toBeUndefined()
    expect(rowIds(wrapper)).toEqual(['iss-134', 'iss-7'])
    expect(wrapper.find('[data-testid="issue-list-search-clear"]').exists()).toBe(false)

    // Title word (case-insensitive ASCII goal word covered by the lib spec).
    await wrapper.get('[data-testid="issue-list-search"]').setValue('账单')
    await settle()
    expect(rowIds(wrapper)).toEqual(['iss-7'])
    expect(router.currentRoute.value.query.q).toBe('账单')
  })

  it('ANDs the search term with the status/track/leader/priority selects', async () => {
    const { wrapper, router } = await mountProjectPage(
      '/projects/proj-1/issues?status=all',
      searchHub(),
    )
    await wrapper.get('[data-testid="issue-list-search"]').setValue('登录')
    await settle()
    expect(rowIds(wrapper)).toEqual(['iss-134'])

    // A conflicting track select drops the hit and shows the filtered-empty state.
    await wrapper.get('[data-testid="issue-filter-track"]').setValue('后端')
    await settle()
    expect(rowIds(wrapper)).toEqual([])
    expect(router.currentRoute.value.query).toMatchObject({ track: '后端', q: '登录' })
    const empty = wrapper.get('[data-testid="issues-filter-empty"]')
    expect(empty.text()).toContain('没有匹配的 issue')
    expect(empty.text()).toContain('换个关键词')

    // Matching track keeps the hit; adding a conflicting priority drops it again.
    await wrapper.get('[data-testid="issue-filter-track"]').setValue('前端')
    await settle()
    expect(rowIds(wrapper)).toEqual(['iss-134'])
    await wrapper.get('[data-testid="issue-filter-priority"]').setValue('low')
    await settle()
    expect(rowIds(wrapper)).toEqual([])
    await wrapper.get('[data-testid="issue-filter-priority"]').setValue('high')
    await wrapper.get('[data-testid="issue-filter-leader"]').setValue('leader-a')
    await settle()
    expect(rowIds(wrapper)).toEqual(['iss-134'])
  })

  it('clears the search term together with the other filters via 清除筛选', async () => {
    const { wrapper, router } = await mountProjectPage(
      '/projects/proj-1/issues?q=%E7%99%BB%E5%BD%95&track=%E5%89%8D%E7%AB%AF',
      searchHub(),
    )
    expect(wrapper.get('[data-testid="issue-list-search"]').element).toHaveProperty('value', '登录')
    expect(rowIds(wrapper)).toEqual(['iss-134'])
    expect(wrapper.get('[data-testid="issue-filter-clear"]').classes()).toContain('active')

    await wrapper.get('[data-testid="issue-filter-clear"]').trigger('click')
    await settle()
    expect(router.currentRoute.value.query).toEqual({})
    expect(rowIds(wrapper)).toEqual(['iss-134', 'iss-7'])
    expect(wrapper.get('[data-testid="issue-list-search"]').element).toHaveProperty('value', '')
  })

  it('shows the filtered-empty state for a no-match search and recovers through its clear button', async () => {
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues', searchHub())
    await wrapper.get('[data-testid="issue-list-search"]').setValue('不存在的词')
    await settle()
    expect(rowIds(wrapper)).toEqual([])
    expect(wrapper.find('[data-testid="issues-empty"]').exists()).toBe(false)
    const empty = wrapper.get('[data-testid="issues-filter-empty"]')
    expect(empty.text()).toContain('没有匹配的 issue')
    expect(empty.text()).toContain('清除筛选')

    await empty.get('[data-testid="issues-filter-clear"]').trigger('click')
    await settle()
    expect(router.currentRoute.value.query).toEqual({})
    expect(rowIds(wrapper)).toEqual(['iss-134', 'iss-7'])
  })

  it('hydrates the search box and rows from the URL query on load', async () => {
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues?q=%23134', searchHub())
    expect(wrapper.get('[data-testid="issue-list-search"]').element).toHaveProperty('value', '#134')
    expect(rowIds(wrapper)).toEqual(['iss-134'])
  })

  it('gives the search box its own full-width row above the filter rail at <=720', () => {
    const bar = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/IssueFilterBar.vue'),
      'utf8',
    )
    const css = bar.slice(bar.indexOf('<style scoped>'), bar.lastIndexOf('</style>'))
    const phone = css.match(/@media \(max-width: 720px\) \{([\s\S]*)\}\s*$/)
    expect(phone, 'filter bar phone media block').toBeTruthy()
    expect(css).toMatch(/\.issue-filter-search \{[^}]*flex:\s*0 1 240px;/s)
    expect(phone![1]!).toMatch(/flex-direction:\s*column;/)
    expect(phone![1]!).toMatch(/\.issue-filter-search \{[^}]*width:\s*100%;/s)
    expect(phone![1]!).toMatch(/\.issue-filter-bar \.ui-list-filter \{[^}]*flex:\s*0 0 auto;/s)
    expect(phone![1]!).toMatch(/height:\s*32px;/)
  })
})
