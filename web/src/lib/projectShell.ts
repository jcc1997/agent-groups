import type { Issue, Project } from '../api/types'
import type { ExecutionNode } from '../api/nodes'
import {
  canonicalIssueStatus,
  hasPendingRequest,
  isArchivedIssue,
} from './issueList'

export const LAST_PROJECT_STORAGE_KEY = 'ag.projects.lastViewedId'

export function isArchivedProject(project: Pick<Project, 'status'> | undefined): boolean {
  return (project?.status ?? '').toLowerCase() === 'archived'
}

/** Read the remembered project id; localStorage failures are tolerated. */
export function readLastProjectId(): string {
  try {
    if (typeof localStorage === 'undefined') return ''
    return (localStorage.getItem(LAST_PROJECT_STORAGE_KEY) ?? '').trim()
  } catch {
    return ''
  }
}

export function rememberLastProjectId(projectId: string): void {
  if (!projectId) return
  try {
    if (typeof localStorage === 'undefined') return
    localStorage.setItem(LAST_PROJECT_STORAGE_KEY, projectId)
  } catch {
    // Storage can be unavailable (private mode / tests); selection still works.
  }
}

/**
 * `/projects` opens the remembered project when it still exists and is not
 * archived; otherwise the first active project, else the first project.
 */
export function selectInitialProjectId(
  projects: readonly Project[],
  rememberedProjectId: string,
): string {
  if (!projects.length) return ''
  const remembered = rememberedProjectId
    ? projects.find((project) => project.id === rememberedProjectId)
    : undefined
  if (remembered && !isArchivedProject(remembered)) return remembered.id
  const firstActive = projects.find((project) => !isArchivedProject(project))
  if (firstActive) return firstActive.id
  return projects[0]?.id ?? ''
}

export interface ProjectIssueCounts {
  /** All non-archived issues of the project. */
  total: number
  /** 进行中 = discussing / ready / in_progress (legacy open/accepting count as live). */
  active: number
  /** 未处理 = draft (草稿). */
  unhandled: number
  /** Issues with a pending request (additive T5 projection; absent → 0). */
  pendingApproval: number
  /** Distinct Leaders owning at least one non-archived issue. */
  leaders: number
}

/**
 * Rail summary counts (feedback 153): how many issues the project has, how
 * many are in progress, how many are unhandled, and how many Leaders take
 * part. Archived issues are excluded like the default issue list filter.
 */
export function projectIssueCounts(issues: readonly Issue[] | undefined): ProjectIssueCounts {
  const list = (issues ?? []).filter((issue) => !isArchivedIssue(issue))
  let active = 0
  let unhandled = 0
  let pendingApproval = 0
  const owners = new Set<string>()
  for (const issue of list) {
    const status = canonicalIssueStatus(issue.status)
    if (status === 'discussing' || status === 'ready' || status === 'in_progress') active += 1
    if (status === 'draft') unhandled += 1
    if (hasPendingRequest(issue)) pendingApproval += 1
    const owner = (issue.ownerAgentId ?? '').trim()
    if (owner) owners.add(owner)
  }
  return { total: list.length, active, unhandled, pendingApproval, leaders: owners.size }
}

export function projectCountsLabel(issues: readonly Issue[] | undefined): string {
  const counts = projectIssueCounts(issues)
  const parts = [
    `${counts.total} 个 issue`,
    `${counts.active} 进行中`,
    `${counts.unhandled} 未处理`,
    `${counts.leaders} 位 Leader`,
  ]
  if (counts.pendingApproval > 0) parts.push(`${counts.pendingApproval} 等批准`)
  return parts.join(' · ')
}

/** Header location summary: repo + default branch, or machine node + directory, else 还没有. */
export function projectLocationSummary(
  project: Pick<Project, 'repoUrl' | 'defaultBranch' | 'nodeId' | 'directory'> | undefined,
  nodes: readonly ExecutionNode[] = [],
): string {
  if (!project) return '还没有'
  const repo = (project.repoUrl ?? '').trim()
  const branch = (project.defaultBranch ?? '').trim()
  if (repo || branch) {
    const branchPart = branch ? ` · 默认分支 ${branch}` : ''
    return `Git 仓库：${repo || '未填写仓库地址'}${branchPart}`
  }
  const nodeId = (project.nodeId ?? '').trim()
  const dir = (project.directory ?? '').trim()
  if (nodeId || dir) {
    const node = nodeId ? nodes.find((item) => item.id === nodeId) : undefined
    const nodeLabel = (node?.name ?? nodeId) || '未选择机器'
    const dirPart = dir ? ` · ${dir}` : ''
    return `机器目录：${nodeLabel}${dirPart}`
  }
  return '还没有'
}
