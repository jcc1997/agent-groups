import type { Issue, Project } from '../api/types'
import type { ExecutionNode } from '../api/nodes'
import { hasPendingRequest, isIncompleteIssue } from './issueList'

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
  active: number
  pendingApproval: number
}

/**
 * Rail summary counts. 「进行中」 = 未完成 (draft + open, legacy accepting
 * counts as open, archived excluded) matching the issue list default filter;
 * pendingRequest is the additive T5 projection (absent → 0).
 */
export function projectIssueCounts(issues: readonly Issue[] | undefined): ProjectIssueCounts {
  const list = issues ?? []
  let active = 0
  let pendingApproval = 0
  for (const issue of list) {
    if (isIncompleteIssue(issue)) active += 1
    if (hasPendingRequest(issue)) pendingApproval += 1
  }
  return { active, pendingApproval }
}

export function projectCountsLabel(issues: readonly Issue[] | undefined): string {
  const counts = projectIssueCounts(issues)
  return `${counts.active} 进行中 · ${counts.pendingApproval} 等批准`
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
