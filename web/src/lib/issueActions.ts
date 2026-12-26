import type { Issue, IssueChange } from '../api/types'

/**
 * T7b issue action + changes helpers: menu availability, actor labels and
 * message links derived from IssueChange (roomId/messageId optional until T5).
 */

export function issueIsArchived(issue: Pick<Issue, 'archivedAt' | 'status'> | undefined | null): boolean {
  if (!issue) return false
  if ((issue.archivedAt ?? '').trim() !== '') return true
  return (issue.status ?? '').trim().toLowerCase() === 'archived'
}

export function issueIsCancelled(issue: Pick<Issue, 'status'> | undefined | null): boolean {
  const status = (issue?.status ?? '').trim().toLowerCase()
  return status === 'cancelled' || status === 'canceled'
}

export function issueIsCompleted(issue: Pick<Issue, 'status'> | undefined | null): boolean {
  const status = (issue?.status ?? '').trim().toLowerCase()
  return status === 'accepted' || status === 'closed'
}

/** `⋯` menu visibility rules (non-applicable items are hidden). */
export function issueActionCanCancel(issue: Pick<Issue, 'status'> | undefined | null): boolean {
  return Boolean(issue) && !issueIsCancelled(issue)
}

export function issueActionCanReopen(issue: Pick<Issue, 'status'> | undefined | null): boolean {
  const status = (issue?.status ?? '').trim().toLowerCase()
  return status === 'accepted' || status === 'closed' || status === 'cancelled' || status === 'canceled'
}

export function issueActionCanArchive(issue: Pick<Issue, 'status' | 'archivedAt'> | undefined | null): boolean {
  if (!issue) return false
  return !issueIsArchived(issue) && (issueIsCompleted(issue) || issueIsCancelled(issue))
}

export function issueActionCanUnarchive(issue: Pick<Issue, 'status' | 'archivedAt'> | undefined | null): boolean {
  return issueIsArchived(issue)
}

/* ------------------------------ changes --------------------------------- */

export interface IssueChangeActorView {
  label: string
  roleTag: string
}

function roleTagFor(role: string): string {
  const raw = role.trim()
  if (!raw) return ''
  const known: Record<string, string> = {
    boss: 'Boss',
    cos: 'CoS',
    leader: 'Leader',
    niuma: 'Niuma',
  }
  return known[raw.toLowerCase()] ?? raw
}

/** Boss/CoS labels win; otherwise actorName, then actorId (plus optional role tag). */
export function issueChangeActorView(change: IssueChange): IssueChangeActorView {
  const role = (change.actorRole ?? '').trim().toLowerCase()
  const actorId = (change.actorId ?? '').trim()
  if (change.isBoss || role === 'boss' || actorId === 'boss' || actorId === 'member_boss') {
    return { label: 'Boss', roleTag: '' }
  }
  if (role === 'cos' || actorId === 'cos') {
    return { label: 'CoS', roleTag: '' }
  }
  const label = (change.actorName ?? '').trim() || actorId || '未知'
  const roleTag = roleTagFor(change.actorRole ?? '')
  return {
    label,
    roleTag: roleTag.toLowerCase() === label.toLowerCase() ? '' : roleTag,
  }
}

function detailRecord(detail: unknown): Record<string, unknown> | undefined {
  if (detail && typeof detail === 'object' && !Array.isArray(detail)) {
    return detail as Record<string, unknown>
  }
  if (typeof detail === 'string' && detail.trim().startsWith('{')) {
    try {
      const parsed = JSON.parse(detail) as unknown
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        return parsed as Record<string, unknown>
      }
    } catch {
      return undefined
    }
  }
  return undefined
}

function detailString(record: Record<string, unknown> | undefined, ...keys: string[]): string {
  if (!record) return ''
  for (const key of keys) {
    const value = record[key]
    if (typeof value === 'string' && value.trim()) return value.trim()
    if (typeof value === 'number' && Number.isFinite(value)) return String(value)
  }
  return ''
}

/** Message id for the link: top-level messageId first, then detail-compatible ids. */
export function issueChangeMessageId(change: Pick<IssueChange, 'messageId' | 'detail'>): string {
  const direct = (change.messageId ?? '').trim()
  if (direct) return direct
  const record = detailRecord(change.detail)
  return detailString(
    record,
    'decisionMessageId',
    'decision_message_id',
    'requestMessageId',
    'request_message_id',
    'messageId',
    'message_id',
  )
}

/**
 * `/rooms/{roomId}#msg-{messageId}` when both are known; otherwise ''. Shows
 * the link for Final Rollup (`issue.complete`), Handback (`task.complete`)
 * and Proposal (`issue.create`) alike once T5 emits roomId/messageId.
 */
export function issueChangeMessageTarget(change: Pick<IssueChange, 'roomId' | 'messageId' | 'detail'>): string {
  const roomId = (change.roomId ?? '').trim()
  if (!roomId) return ''
  const messageId = issueChangeMessageId(change)
  if (!messageId) return ''
  return `/rooms/${encodeURIComponent(roomId)}#msg-${encodeURIComponent(messageId)}`
}

export function issueChangeKey(change: IssueChange): string {
  return `${change.id}:${change.action}:${change.createdAt}`
}
