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
import { issue } from './projectTestUtils'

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
