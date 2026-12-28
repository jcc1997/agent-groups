import type { Agent, Issue } from '../api/types'
import { issueStatusLabel } from './status'

/**
 * Resolve `#<number>` message references to project issues (PRD message stream:
 * `#11` becomes a link, hovering shows the issue title and status).
 *
 * Issue numbers are only unique inside one project, so the renderer needs an
 * explicit project context (current project route, a Boss message's recorded
 * `viewUrl`, or the room leader's bound default project). Without a context
 * the reference stays plain text instead of risking a cross-project link.
 */
export interface IssueRefTarget {
  projectId: string
  issueId: string
  number: number
  title: string
  status: string
  statusLabel: string
  /** In-app route to the issue detail page. */
  href: string
  /** Hover tooltip: title plus status label (e.g. `断网记账 · 进行中`). */
  tooltip: string
}

export function issueRefHref(projectId: string, issueId: string): string {
  return `/projects/${encodeURIComponent(projectId)}/issues/${encodeURIComponent(issueId)}`
}

/** Build one link target from an issue; null when the number/id/project is unusable. */
export function issueRefTarget(
  issue: Pick<Issue, 'id' | 'projectId' | 'number' | 'title' | 'status'>,
  projectIdOverride = '',
): IssueRefTarget | null {
  if (!issue || !issue.id) return null
  const number = Number(issue.number ?? 0)
  if (!Number.isInteger(number) || number <= 0) return null
  const projectId = (projectIdOverride || issue.projectId || '').trim()
  if (!projectId) return null
  const title = (issue.title ?? '').trim()
  const status = (issue.status ?? '').trim()
  const statusLabel = status ? issueStatusLabel(status) : ''
  const tooltip = [title, statusLabel].filter(Boolean).join(' · ')
  return {
    projectId,
    issueId: issue.id,
    number,
    title,
    status,
    statusLabel,
    href: issueRefHref(projectId, issue.id),
    tooltip,
  }
}

/** Index issues by their per-project `#number`. */
export function issueRefsByNumber(
  issues: readonly Issue[],
  projectIdOverride = '',
): Map<number, IssueRefTarget> {
  const map = new Map<number, IssueRefTarget>()
  for (const issue of issues) {
    const target = issueRefTarget(issue, projectIdOverride)
    if (target && !map.has(target.number)) map.set(target.number, target)
  }
  return map
}

/**
 * Extract a project id from a Hub-internal project route/URL
 * (`/projects/<id>[...]`). Anything else (other routes, external or
 * protocol-relative URLs) has no project context and returns ''.
 */
export function projectIdFromUrl(url: string | null | undefined): string {
  const value = (url ?? '').trim()
  if (!value || !value.startsWith('/') || value.startsWith('//')) return ''
  const path = value.split(/[?#]/)[0] ?? ''
  const match = /^\/projects\/([^/]+)(?:\/|$)/.exec(path)
  if (!match?.[1]) return ''
  try {
    return decodeURIComponent(match[1])
  } catch {
    return match[1]
  }
}

/**
 * Explicit project context of a leader/team room: only the leader's bound
 * default project (`effectiveConfig.defaultProjectId`, or the legacy workspace
 * binding's `projectId`). No binding means no context.
 */
export function leaderProjectId(
  agent: Pick<Agent, 'effectiveConfig' | 'workspaceBinding'> | null | undefined,
): string {
  return (
    agent?.effectiveConfig?.defaultProjectId?.trim() ||
    agent?.workspaceBinding?.projectId?.trim() ||
    ''
  )
}
