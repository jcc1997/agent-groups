import type { Agent, Issue } from '../api/types'
import { isArchivedAgent } from './leaderView'
import { parsePlaybookTracks } from './playbook'

/**
 * T6b issue list view model: URL-backed filters, fixed sort order, status
 * copy and Playbook/leader option helpers.
 *
 * Everything here is pure and view-only: filtering never mutates the issues
 * or calls an API, and unknown URL values are ignored (or match nothing for
 * open-ended ids/names) without changing the address the Boss opened.
 */
export const ISSUE_FILTER_NONE = '__none__'

export type IssueStatusFilter =
  | 'incomplete'
  | 'draft'
  | 'discussing'
  | 'ready'
  | 'in_progress'
  | 'accepted'
  | 'cancelled'
  | 'archived'
  | 'all'

export interface IssueListFilters {
  status: IssueStatusFilter
  /** '' = any, ISSUE_FILTER_NONE = unset, otherwise exact issue.track. */
  track: string
  /** '' = any, ISSUE_FILTER_NONE = unassigned, otherwise exact ownerAgentId. */
  leader: string
  /** '' = any, otherwise high | medium | low. */
  priority: string
  /** Free-text issue search (number / title / goal / frame); '' = no search. */
  q: string
}

export const DEFAULT_ISSUE_LIST_FILTERS: IssueListFilters = {
  status: 'incomplete',
  track: '',
  leader: '',
  priority: '',
  q: '',
}

export const ISSUE_LIST_QUERY_KEYS = ['status', 'track', 'leader', 'priority', 'q'] as const

export interface IssueFilterOption {
  value: string
  label: string
}

export const ISSUE_STATUS_FILTER_OPTIONS: readonly { value: IssueStatusFilter; label: string }[] = [
  { value: 'incomplete', label: '未完成' },
  { value: 'draft', label: '草稿' },
  { value: 'discussing', label: '需求讨论 / 定稿中' },
  { value: 'ready', label: '定稿待做' },
  { value: 'in_progress', label: '进行中' },
  { value: 'accepted', label: '已完成' },
  { value: 'cancelled', label: '已取消' },
  { value: 'archived', label: '已归档' },
  { value: 'all', label: '全部' },
]

export const ISSUE_PRIORITY_FILTER_OPTIONS: readonly IssueFilterOption[] = [
  { value: '', label: '全部优先级' },
  { value: 'high', label: '高' },
  { value: 'medium', label: '中' },
  { value: 'low', label: '低' },
]

export const ISSUE_PRIORITY_OPTIONS: readonly IssueFilterOption[] = [
  { value: 'high', label: '高' },
  { value: 'medium', label: '中' },
  { value: 'low', label: '低' },
]

export const ISSUE_PRIORITY_LABELS: Record<string, string> = {
  high: '高',
  medium: '中',
  low: '低',
}

/**
 * Map legacy/raw statuses onto the #71 issue lifecycle: accepting/rejected →
 * in_progress, closed → accepted, open → discussing (same as backend
 * work.DisplayIssueStatus).
 */
export function canonicalIssueStatus(status: string | undefined): string {
  const raw = (status ?? '').trim().toLowerCase()
  if (raw === 'accepting' || raw === 'rejected') return 'in_progress'
  if (raw === 'closed') return 'accepted'
  if (raw === 'open') return 'discussing'
  return raw
}

export function isArchivedIssue(issue: Pick<Issue, 'status' | 'archivedAt'>): boolean {
  if ((issue.archivedAt ?? '').trim() !== '') return true
  return (issue.status ?? '').trim().toLowerCase() === 'archived'
}

/** 未完成 = draft / discussing / ready / in_progress; archived is excluded. */
export function isIncompleteIssue(issue: Pick<Issue, 'status' | 'archivedAt'>): boolean {
  if (isArchivedIssue(issue)) return false
  const status = canonicalIssueStatus(issue.status)
  return status === 'draft' || status === 'discussing' || status === 'ready' || status === 'in_progress'
}

export function hasPendingRequest(issue: Pick<Issue, 'pendingRequest'>): boolean {
  const request = issue.pendingRequest
  return Boolean(request && typeof request === 'object' && !Array.isArray(request))
}

export function issueListStatusLabel(status: string | undefined): string {
  const canonical = canonicalIssueStatus(status)
  const labels: Record<string, string> = {
    draft: '草稿',
    discussing: '需求讨论 / 定稿中',
    ready: '定稿待做',
    in_progress: '进行中',
    accepted: '已完成',
    cancelled: '已取消',
    archived: '已归档',
  }
  if (labels[canonical]) return labels[canonical]!
  const raw = (status ?? '').trim()
  return raw || '—'
}

export function issueListStatusTone(status: string | undefined): string {
  const canonical = canonicalIssueStatus(status)
  if (canonical === 'accepted') return 'done'
  if (canonical === 'cancelled') return 'bad'
  if (canonical === 'in_progress') return 'active'
  if (canonical === 'draft' || canonical === 'discussing' || canonical === 'ready') return 'draft'
  return ''
}

export function issuePriorityLabel(priority: string | undefined): string {
  const raw = (priority ?? '').trim()
  if (!raw) return '—'
  return ISSUE_PRIORITY_LABELS[raw.toLowerCase()] ?? raw
}

export function issuePriorityTone(priority: string | undefined): string {
  const raw = (priority ?? '').trim().toLowerCase()
  if (raw === 'high' || raw === 'medium' || raw === 'low') return raw
  return ''
}

export function issueTaskProgress(issue: Pick<Issue, 'taskDone' | 'taskTotal'>): string {
  return `${issue.taskDone ?? 0}/${issue.taskTotal ?? 0}`
}

export function issueEmptyDescription(): string {
  return 'issue 是项目的推进单位，Leader 会按目标拆任务并验收。可以先跟 CoS 说说你想做什么，或直接点「＋ 新建 issue」。'
}

export function issueFilteredEmptyDescription(): string {
  return '当前筛选下没有 issue。可以调整筛选条件，或清除筛选查看未完成 issue。'
}

/* ----------------------------- URL query ----------------------------- */

export type IssueQueryValue = string | number | null | undefined | (string | number | null | undefined)[]
export type IssueQuery = Record<string, IssueQueryValue>

function firstQueryValue(value: IssueQueryValue): string {
  if (typeof value === 'string') return value
  if (Array.isArray(value)) {
    for (const item of value) {
      if (typeof item === 'string') return item
    }
  }
  return ''
}

function parseStatusFilter(value: string): IssueStatusFilter {
  const raw = value.trim().toLowerCase()
  for (const option of ISSUE_STATUS_FILTER_OPTIONS) {
    if (option.value === raw) return option.value
  }
  return DEFAULT_ISSUE_LIST_FILTERS.status
}

export function parsePriorityFilter(value: string): string {
  const raw = value.trim().toLowerCase()
  return raw === 'high' || raw === 'medium' || raw === 'low' ? raw : ''
}

/** Parse the URL query into filters; unknown/omitted values fall back to defaults. */
export function parseIssueListFilters(query: unknown): IssueListFilters {
  const record = (query && typeof query === 'object' ? query : {}) as Record<string, IssueQueryValue>
  return {
    status: parseStatusFilter(firstQueryValue(record.status)),
    track: firstQueryValue(record.track).trim(),
    leader: firstQueryValue(record.leader).trim(),
    priority: parsePriorityFilter(firstQueryValue(record.priority)),
    q: firstQueryValue(record.q).trim(),
  }
}

/** Drop defaults so the URL stays clean; preserves unrelated query params. */
export function withIssueListFilters(current: IssueQuery, filters: IssueListFilters): IssueQuery {
  const next: IssueQuery = { ...current }
  for (const key of ISSUE_LIST_QUERY_KEYS) delete next[key]
  if (filters.status !== DEFAULT_ISSUE_LIST_FILTERS.status) next.status = filters.status
  if (filters.track) next.track = filters.track
  if (filters.leader) next.leader = filters.leader
  if (filters.priority) next.priority = filters.priority
  const q = filters.q.trim()
  if (q) next.q = q
  return next
}

export function withoutIssueListFilters(current: IssueQuery): IssueQuery {
  const next: IssueQuery = { ...current }
  for (const key of ISSUE_LIST_QUERY_KEYS) delete next[key]
  return next
}

export function hasActiveIssueFilters(filters: IssueListFilters): boolean {
  return (
    filters.status !== DEFAULT_ISSUE_LIST_FILTERS.status ||
    Boolean(filters.track) ||
    Boolean(filters.leader) ||
    Boolean(filters.priority) ||
    Boolean(filters.q.trim())
  )
}

export function normalizeIssueFilterPatch(
  current: IssueListFilters,
  key: keyof IssueListFilters,
  rawValue: string,
): IssueListFilters {
  const value = rawValue ?? ''
  switch (key) {
    case 'status':
      return { ...current, status: parseStatusFilter(value) }
    case 'priority':
      return { ...current, priority: parsePriorityFilter(value) }
    case 'track':
      return { ...current, track: value.trim() }
    case 'leader':
      return { ...current, leader: value.trim() }
    // Search text is kept verbatim in the store; matching and URL writing trim it.
    case 'q':
      return { ...current, q: value }
  }
}

/* ------------------------------ filtering ------------------------------ */

export function matchesStatusFilter(
  issue: Pick<Issue, 'status' | 'archivedAt'>,
  filter: IssueStatusFilter,
): boolean {
  if (filter === 'all') return true
  if (filter === 'archived') return isArchivedIssue(issue)
  if (isArchivedIssue(issue)) return false
  if (filter === 'incomplete') return isIncompleteIssue(issue)
  return canonicalIssueStatus(issue.status) === filter
}

const ISSUE_SEARCH_NUMBER = /^#?\s*(\d+)$/

/**
 * Free-text issue search (#143). Empty/blank q matches everything. A numeric
 * term ("134" or "#134") also matches the issue number; any term is compared
 * case-insensitively as a substring of title, goal and frame.
 */
export function matchesIssueSearch(
  issue: Pick<Issue, 'number' | 'title' | 'goal' | 'frame'>,
  q: string | undefined,
): boolean {
  const needle = (q ?? '').trim().toLowerCase()
  if (!needle) return true
  const numberMatch = ISSUE_SEARCH_NUMBER.exec(needle)
  if (numberMatch) {
    // Legacy payloads default number to 0 (never a real issue number).
    const number = issue.number ?? 0
    if (number > 0 && number === Number(numberMatch[1])) return true
  }
  const fields = [issue.title, issue.goal, issue.frame ?? '']
  return fields.some((field) => (field ?? '').toLowerCase().includes(needle))
}

export function matchesIssueFilters(issue: Issue, filters: IssueListFilters): boolean {
  if (!matchesStatusFilter(issue, filters.status)) return false
  if (filters.track) {
    const track = (issue.track ?? '').trim()
    if (filters.track === ISSUE_FILTER_NONE) {
      if (track) return false
    } else if (track !== filters.track) {
      return false
    }
  }
  if (filters.leader) {
    const owner = (issue.ownerAgentId ?? '').trim()
    if (filters.leader === ISSUE_FILTER_NONE) {
      if (owner) return false
    } else if (owner !== filters.leader) {
      return false
    }
  }
  if (filters.priority) {
    const priority = (issue.priority ?? '').trim().toLowerCase()
    if (priority !== filters.priority.toLowerCase()) return false
  }
  if (!matchesIssueSearch(issue, filters.q)) return false
  return true
}

export function filterIssuesByFilters<T extends Issue>(
  issues: readonly T[],
  filters: IssueListFilters,
): T[] {
  return issues.filter((issue) => matchesIssueFilters(issue, filters))
}

/** Fixed sort: pending approval first, updatedAt desc, number asc, id asc. */
export function sortIssuesForList<T extends Issue>(issues: readonly T[]): T[] {
  const timestamp = (value: string | undefined): number => {
    if (!value) return Number.NEGATIVE_INFINITY
    const parsed = Date.parse(value)
    return Number.isNaN(parsed) ? Number.NEGATIVE_INFINITY : parsed
  }
  return [...issues].sort((a, b) => {
    const pendingA = hasPendingRequest(a) ? 1 : 0
    const pendingB = hasPendingRequest(b) ? 1 : 0
    if (pendingA !== pendingB) return pendingB - pendingA
    const updatedA = timestamp(a.updatedAt)
    const updatedB = timestamp(b.updatedAt)
    if (updatedA !== updatedB) return updatedB - updatedA
    const numberA = a.number ?? 0
    const numberB = b.number ?? 0
    if (numberA !== numberB) return numberA - numberB
    return a.id.localeCompare(b.id)
  })
}

export function visibleIssuesForList<T extends Issue>(
  issues: readonly T[],
  filters: IssueListFilters,
): T[] {
  return sortIssuesForList(filterIssuesByFilters(issues, filters))
}

/* ------------------------------- options ------------------------------- */

export function issueTracksFromPlaybook(content: string): string[] {
  return parsePlaybookTracks(content).map((track) => track.name)
}

/** Track filter options (includes all + none); keeps a current unknown track visible. */
export function trackFilterOptions(tracks: readonly string[], current = ''): IssueFilterOption[] {
  const options: IssueFilterOption[] = [{ value: '', label: '全部 Track' }]
  const seen = new Set<string>([''])
  for (const raw of tracks) {
    const name = (raw ?? '').trim()
    if (!name || seen.has(name) || name === ISSUE_FILTER_NONE) continue
    seen.add(name)
    options.push({ value: name, label: name })
  }
  if (current && current !== ISSUE_FILTER_NONE && !seen.has(current)) {
    options.push({ value: current, label: current })
  }
  options.push({ value: ISSUE_FILTER_NONE, label: '未设置 Track' })
  return options
}

/** Active (non-archived) Leaders available for the create dialog. */
export function activeLeaderOptions(agents: readonly Agent[]): IssueFilterOption[] {
  const options: IssueFilterOption[] = []
  const seen = new Set<string>()
  for (const agent of agents) {
    const id = (agent.id ?? '').trim()
    if (!id || seen.has(id)) continue
    if ((agent.role ?? '').toLowerCase() !== 'leader') continue
    if (isArchivedAgent(agent)) continue
    seen.add(id)
    options.push({ value: id, label: (agent.name ?? '').trim() || id })
  }
  return options
}

/** Leader filter options: active Leaders + owners seen on issues + unassigned. */
export function leaderFilterOptions(
  agents: readonly Agent[],
  issues: readonly Issue[],
  current = '',
): IssueFilterOption[] {
  const options: IssueFilterOption[] = [{ value: '', label: '全部 Leader' }]
  const seen = new Set<string>([''])
  for (const option of activeLeaderOptions(agents)) {
    if (seen.has(option.value)) continue
    seen.add(option.value)
    options.push(option)
  }
  for (const issue of issues) {
    const id = (issue.ownerAgentId ?? '').trim()
    if (!id || seen.has(id) || id === ISSUE_FILTER_NONE) continue
    const agent = agents.find((item) => (item.id ?? '').trim() === id)
    seen.add(id)
    options.push({
      value: id,
      label: (issue.ownerName ?? '').trim() || (agent?.name ?? '').trim() || id,
    })
  }
  if (current && current !== ISSUE_FILTER_NONE && !seen.has(current)) {
    options.push({ value: current, label: current })
  }
  options.push({ value: ISSUE_FILTER_NONE, label: '未指派' })
  return options
}

export interface IssueLeaderDisplay {
  label: string
  hasOwner: boolean
  seed: string
}

export interface CreateIssueFormValue {
  title: string
  goal: string
  track: string
  priority: string
  ownerAgentId: string
  waitingOnIssueId: string
}

export function issueLeaderDisplay(
  issue: Pick<Issue, 'ownerAgentId' | 'ownerName'>,
  agents: readonly Agent[],
): IssueLeaderDisplay {
  const ownerAgentId = (issue.ownerAgentId ?? '').trim()
  const agent = ownerAgentId ? agents.find((item) => (item.id ?? '').trim() === ownerAgentId) : undefined
  const label =
    (agent?.name ?? '').trim() ||
    (issue.ownerName ?? '').trim() ||
    ownerAgentId ||
    '未指派'
  return { label, hasOwner: label !== '未指派', seed: ownerAgentId || label }
}
