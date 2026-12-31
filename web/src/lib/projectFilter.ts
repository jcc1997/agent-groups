import type { Issue } from '../api/types'

/**
 * Project page issue view filter (Boss seq219).
 *
 * Pure view-only filtering: never mutates issue status or calls a write
 * API. The default `active` view keeps the #71 live lifecycle states
 * (draft / discussing / ready / in_progress) and hides `accepted` /
 * `cancelled` history until the Boss asks for it.
 */
export type IssueFilter = 'active' | 'accepted' | 'cancelled' | 'all'

export interface IssueFilterOption {
  value: IssueFilter
  label: string
}

export const DEFAULT_ISSUE_FILTER: IssueFilter = 'active'

export const ISSUE_FILTER_OPTIONS: readonly IssueFilterOption[] = [
  { value: 'active', label: '未完成' },
  { value: 'accepted', label: '已验收' },
  { value: 'cancelled', label: '已取消' },
  { value: 'all', label: '全部' },
]

export function isActiveIssueStatus(status: string): boolean {
  return status === 'draft' || status === 'discussing' || status === 'ready' || status === 'in_progress'
}

export function matchesIssueFilter(status: string, filter: IssueFilter): boolean {
  switch (filter) {
    case 'active':
      return isActiveIssueStatus(status)
    case 'accepted':
      return status === 'accepted'
    case 'cancelled':
      return status === 'cancelled'
    case 'all':
      return true
  }
}

export function filterIssues<T extends Pick<Issue, 'status'>>(
  items: readonly T[],
  filter: IssueFilter,
): T[] {
  return items.filter((item) => matchesIssueFilter(item.status, filter))
}

export function issueFilterLabel(filter: IssueFilter): string {
  return ISSUE_FILTER_OPTIONS.find((option) => option.value === filter)?.label ?? '全部'
}

export function issueFilterEmptyText(filter: IssueFilter, hasAny: boolean): string {
  if (!hasAny) return '还没有 issue。'
  if (filter === 'active') return '当前筛选下没有未完成 issue。'
  if (filter === 'accepted') return '当前筛选下没有已验收 issue。'
  if (filter === 'cancelled') return '当前筛选下没有已取消 issue。'
  return '当前筛选下没有 issue。'
}

export function issueFilterRailEmptyText(filter: IssueFilter): string {
  if (filter === 'active') return '当前筛选无未完成 issue'
  if (filter === 'accepted') return '当前筛选无已验收 issue'
  if (filter === 'cancelled') return '当前筛选无已取消 issue'
  return '当前筛选无 issue'
}
