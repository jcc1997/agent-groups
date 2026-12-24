import type { Requirement } from '../api/types'

/**
 * Project page requirement view filter (Boss seq219).
 *
 * Pure view-only filtering: never mutates requirement status or calls a write
 * API. The default `active` view keeps `open` and `accepting` (including
 * ownerless accepting requirements awaiting Boss acceptance) and hides
 * `accepted` / `cancelled` history until the Boss asks for it.
 */
export type RequirementFilter = 'active' | 'accepted' | 'cancelled' | 'all'

export interface RequirementFilterOption {
  value: RequirementFilter
  label: string
}

export const DEFAULT_REQUIREMENT_FILTER: RequirementFilter = 'active'

export const REQUIREMENT_FILTER_OPTIONS: readonly RequirementFilterOption[] = [
  { value: 'active', label: '未完成' },
  { value: 'accepted', label: '已验收' },
  { value: 'cancelled', label: '已取消' },
  { value: 'all', label: '全部' },
]

export function isActiveRequirementStatus(status: string): boolean {
  return status === 'open' || status === 'accepting'
}

export function matchesRequirementFilter(status: string, filter: RequirementFilter): boolean {
  switch (filter) {
    case 'active':
      return isActiveRequirementStatus(status)
    case 'accepted':
      return status === 'accepted'
    case 'cancelled':
      return status === 'cancelled'
    case 'all':
      return true
  }
}

export function filterRequirements<T extends Pick<Requirement, 'status'>>(
  items: readonly T[],
  filter: RequirementFilter,
): T[] {
  return items.filter((item) => matchesRequirementFilter(item.status, filter))
}

export function requirementFilterLabel(filter: RequirementFilter): string {
  return REQUIREMENT_FILTER_OPTIONS.find((option) => option.value === filter)?.label ?? '全部'
}

export function requirementFilterEmptyText(filter: RequirementFilter, hasAny: boolean): string {
  if (!hasAny) return '还没有需求。'
  if (filter === 'active') return '当前筛选下没有未完成需求。'
  if (filter === 'accepted') return '当前筛选下没有已验收需求。'
  if (filter === 'cancelled') return '当前筛选下没有已取消需求。'
  return '当前筛选下没有需求。'
}

export function requirementFilterRailEmptyText(filter: RequirementFilter): string {
  if (filter === 'active') return '当前筛选无未完成需求'
  if (filter === 'accepted') return '当前筛选无已验收需求'
  if (filter === 'cancelled') return '当前筛选无已取消需求'
  return '当前筛选无需求'
}
