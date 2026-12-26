import type { Agent, Issue, IssuePendingRequest, Task } from '../api/types'

/**
 * T7a issue detail view helpers: task status labels/anchors/dependencies,
 * Playbook Track options, empty Frame copy and the pending-approval banner.
 * Pure functions only so the page and tests share the exact display rules.
 */

/* --------------------------------- tasks -------------------------------- */

export function issueTaskStatusLabel(status: string | undefined): string {
  const raw = (status ?? '').trim().toLowerCase()
  if (!raw || raw === 'backlog' || raw === 'todo' || raw === 'pending' || raw === 'draft') return '待处理'
  if (raw === 'in_progress' || raw === 'doing' || raw === 'active' || raw === 'working' || raw === 'open') {
    return '进行中'
  }
  if (raw === 'blocked') return '阻塞'
  if (raw === 'done' || raw === 'completed' || raw === 'complete' || raw === 'accepted') return '完成'
  if (raw === 'cancelled' || raw === 'canceled' || raw === 'cancel' || raw === 'closed') return '取消'
  return (status ?? '').trim() || '待处理'
}

export function issueTaskStatusTone(status: string | undefined): string {
  const raw = (status ?? '').trim().toLowerCase()
  if (raw === 'done' || raw === 'completed' || raw === 'complete' || raw === 'accepted') return 'done'
  if (raw === 'in_progress' || raw === 'doing' || raw === 'active' || raw === 'working' || raw === 'open') {
    return 'active'
  }
  if (raw === 'blocked') return 'warn'
  if (raw === 'cancelled' || raw === 'canceled' || raw === 'cancel' || raw === 'closed') return 'bad'
  return 'muted'
}

/** Anchor id for a task row (`task-{number}` only when number > 0). */
export function taskAnchorId(task: Pick<Task, 'number'>): string {
  const number = task.number ?? 0
  return number > 0 ? `task-${number}` : ''
}

/** Parse `#task-2` / `task-2` route hash into its anchor id; otherwise ''. */
export function taskAnchorFromHash(hash: string | undefined): string {
  const clean = (hash ?? '').trim().replace(/^#/, '')
  return /^task-\d+$/.test(clean) ? clean : ''
}

export interface TaskDependencyDisplay {
  id: string
  label: string
}

/**
 * Dependencies as task number/ID labels. `dependsOnIds` wins; legacy
 * `dependsOn` (including the backend's literal "[]") remains readable.
 */
export function taskDependencyDisplays(
  task: Pick<Task, 'dependsOnIds' | 'dependsOn'>,
  tasks: readonly Task[],
): TaskDependencyDisplay[] {
  const ids = Array.isArray(task.dependsOnIds)
    ? task.dependsOnIds.map((id) => id.trim()).filter(Boolean)
    : []
  if (ids.length) {
    return ids.map((id) => {
      const found = tasks.find((item) => item.id === id)
      const number = found?.number ?? 0
      return {
        id,
        label: number > 0 ? `#${number} · ${id}` : id,
      }
    })
  }
  const legacy = (task.dependsOn ?? '').trim()
  if (!legacy || legacy === '[]' || legacy === 'null') return []
  return [{ id: legacy, label: legacy }]
}

/** Brief Markdown falls back to the legacy description when empty. */
export function taskBriefSource(task: Pick<Task, 'brief' | 'description'>): string {
  const brief = (task.brief ?? '').trim()
  if (brief) return task.brief ?? ''
  return (task.description ?? '').trim()
}

/* -------------------------------- tracks -------------------------------- */

export interface IssueSelectOption {
  value: string
  label: string
}

/** Track select options: Playbook Tracks + 未设置 (keeps an unknown current value visible). */
export function issueTrackSelectOptions(
  tracks: readonly string[],
  current = '',
): IssueSelectOption[] {
  const options: IssueSelectOption[] = [{ value: '', label: '未设置' }]
  const seen = new Set<string>([''])
  for (const raw of tracks) {
    const name = (raw ?? '').trim()
    if (!name || seen.has(name)) continue
    seen.add(name)
    options.push({ value: name, label: name })
  }
  const value = (current ?? '').trim()
  if (value && !seen.has(value)) options.push({ value, label: value })
  return options
}

/* ------------------------------- pending -------------------------------- */

const PENDING_KIND_LABELS: Record<string, string> = {
  handback: 'Handback',
  final_rollup: 'Final Rollup',
  proposal: 'Proposal',
}

export function pendingRequestKindLabel(kind: string | undefined): string {
  const raw = (kind ?? '').trim()
  if (!raw) return '请求'
  const known = PENDING_KIND_LABELS[raw.toLowerCase()]
  if (known) return known
  const pretty = raw.replace(/[_-]+/g, ' ').trim()
  if (!pretty) return raw
  // Keep non-Latin labels readable; title-case Latin words (e.g. Meeting Request).
  return pretty.replace(/[A-Za-z][A-Za-z0-9]*/g, (word) => word.charAt(0).toUpperCase() + word.slice(1).toLowerCase())
}

export interface PendingRequestBanner {
  copy: string
  path: string
  kindLabel: string
  authorName: string
  kind: string
}

/** Only in-site paths are preferred over the canonical room-message URL. */
function internalPath(value: string | undefined): string {
  const raw = (value ?? '').trim()
  if (!raw || !raw.startsWith('/') || raw.startsWith('//')) return ''
  return raw
}

/** `/rooms/{roomId}#msg-{messageId}`, preferring an in-site request URL. */
export function pendingRequestTarget(request: IssuePendingRequest): string {
  const messageId = (request.messageId ?? '').trim()
  const anchor = messageId ? `#msg-${encodeURIComponent(messageId)}` : ''
  const explicit = internalPath(request.url)
  if (explicit) {
    if (!anchor || explicit.includes('#msg-')) return explicit
    // Guarantee the route carries the message anchor.
    const base = explicit.split('#')[0] ?? explicit
    return `${base}${anchor}`
  }
  const roomId = (request.roomId ?? '').trim()
  if (!roomId) return ''
  return `/rooms/${encodeURIComponent(roomId)}${anchor}`
}

/** Banner copy `「{authorName}请你批 {kindLabel}」` and click target, or null when absent. */
export function issuePendingRequestBanner(request: IssuePendingRequest | undefined): PendingRequestBanner | null {
  if (!request || typeof request !== 'object' || Array.isArray(request)) return null
  const authorName = (request.authorName ?? '').trim() || (request.authorId ?? '').trim() || 'Leader'
  const kindLabel = pendingRequestKindLabel(request.kind)
  return {
    copy: `「${authorName}请你批 ${kindLabel}」`,
    path: pendingRequestTarget(request),
    kindLabel,
    authorName,
    kind: (request.kind ?? '').trim(),
  }
}

/* --------------------------------- frame -------------------------------- */

/** Owner display name for the empty Frame copy (ownerName/agents owner; 无 owner 用 Leader). */
export function issueFrameOwnerName(
  issue: Pick<Issue, 'ownerAgentId' | 'ownerName'>,
  agents: readonly Agent[],
): string {
  const ownerId = (issue.ownerAgentId ?? '').trim()
  const agent = ownerId ? agents.find((item) => item.id === ownerId) : undefined
  const name = (agent?.name ?? '').trim() || (issue.ownerName ?? '').trim()
  return name || 'Leader'
}

export function emptyIssueFrameCopy(
  issue: Pick<Issue, 'ownerAgentId' | 'ownerName'>,
  agents: readonly Agent[],
): string {
  return `${issueFrameOwnerName(issue, agents)}还没写 Frame`
}
