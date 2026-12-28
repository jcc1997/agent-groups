import type { MessageContent } from '../api/types'
import { formatClock } from './format'
import type { ThreadReplyView } from '../types'

/**
 * Main-conversation summary projection for a thread root.
 *
 * Only loaded data is used: the root content plus attached replies, with an
 * optional room-wide message list to find decisions made outside the thread.
 * Unresolved `{ type: 'request', kind }` content objects produce the
 * "Handback 等小周批" hint; once any matching decision (`{ type: 'decision',
 * request: messageId }`) exists in the thread or room the hint is dropped.
 */
export interface ThreadSummaryReplySource {
  id?: string
  name?: string
  authorName?: string
  role?: string
  from?: string
  authorKind?: string
  kind?: string
  content?: readonly MessageContent[] | null
  /** Server-derived request projections aligned with request content parts. */
  requests?: readonly { status?: string }[]
  text?: string
  seq?: number
  at?: string
  ts?: string
  threadRootId?: string
  pending?: boolean
  failed?: boolean
  data?: unknown
  replies?: readonly ThreadReplyView[]
}

export interface ThreadSummaryContext {
  /** All loaded room messages (raw API or view models), used for decisions / display names. */
  messages?: readonly ThreadSummaryReplySource[]
  leaderName?: string
  cosName?: string
  /** Root message id when the root object does not carry one. */
  rootId?: string
}

export interface ThreadPendingRequest {
  kind: string
  label: string
  waitingName: string
  /** Ready-to-render text such as `Handback 等小周批`. */
  text: string
}

export interface ThreadSummary {
  count: number
  repliers: string[]
  latest?: { name: string; at?: string }
  pendingRequest?: ThreadPendingRequest
}

const REQUEST_LABELS: Record<string, string> = {
  handback: 'Handback',
  final_rollup: 'Final Rollup',
  proposal: 'Proposal',
}

function requestKindLabel(kind: string): string {
  return REQUEST_LABELS[kind] ?? (kind || '请求')
}

/** Thread messages use the room-wide seq order; local optimistic messages (seq 0) stay last. */
export function compareThreadSeq(
  a: { seq?: number; id?: string },
  b: { seq?: number; id?: string },
): number {
  const aSeq = a.seq ?? 0
  const bSeq = b.seq ?? 0
  if (aSeq === bSeq) return 0
  if (aSeq === 0) return 1
  if (bSeq === 0) return -1
  return aSeq - bSeq
}

export function orderThreadReplies<T extends { seq?: number; id?: string }>(replies: readonly T[]): T[] {
  return replies
    .map((reply, index) => ({ reply, index }))
    .sort((a, b) => compareThreadSeq(a.reply, b.reply) || a.index - b.index)
    .map((entry) => entry.reply)
}

function contentObjects(content: readonly MessageContent[] | null | undefined): Record<string, unknown>[] {
  if (!Array.isArray(content)) return []
  const out: Record<string, unknown>[] = []
  for (const part of content) {
    if (part && typeof part === 'object') out.push(part as Record<string, unknown>)
  }
  return out
}

function stringField(record: Record<string, unknown>, key: string): string {
  const value = record[key]
  return typeof value === 'string' ? value.trim() : ''
}

function sourceName(source: ThreadSummaryReplySource): string {
  if (typeof source.name === 'string' && source.name.trim()) return source.name.trim()
  if (typeof source.authorName === 'string' && source.authorName.trim()) return source.authorName.trim()
  return ''
}

function inferApproverName(
  sources: readonly ThreadSummaryReplySource[],
  kind: 'leader' | 'cos',
): string {
  for (const source of sources) {
    const markers = `${source.role ?? ''} ${source.authorKind ?? ''} ${source.from ?? ''}`.toLowerCase()
    if (kind === 'leader' && !markers.includes('leader')) continue
    if (kind === 'cos' && !markers.includes('cos')) continue
    const name = sourceName(source)
    if (name) return name
  }
  return ''
}

function namedSourceIds(sources: readonly ThreadSummaryReplySource[]): string[] {
  const ids = new Set<string>()
  for (const source of sources) {
    if (source.id) ids.add(source.id)
  }
  return [...ids]
}

function collectDecisions(
  source: ThreadSummaryReplySource,
  decisionRequests: Set<string>,
): void {
  if (source.failed || source.pending) return
  for (const part of contentObjects(source.content)) {
    if (part.type === 'decision' && typeof part.request === 'string' && part.request) {
      decisionRequests.add(part.request)
    }
  }
  // Legacy decision messages (data.refMessageId) also settle a request.
  if (source.kind === 'decision' && source.data && typeof source.data === 'object') {
    const data = source.data as Record<string, unknown>
    const ref = typeof data.refMessageId === 'string' ? data.refMessageId : ''
    if (ref) decisionRequests.add(ref)
  }
}

function collectRequests(
  source: ThreadSummaryReplySource,
  fallbackId: string,
  seen: Set<string>,
  requests: Array<{ messageId: string; part: Record<string, unknown> }>,
): void {
  if (source.failed) return
  const messageId = source.id || fallbackId
  let requestIndex = 0
  for (const part of contentObjects(source.content)) {
    if (part.type !== 'request') continue
    // Server projections are in request-part order. A withdrawn/approved/
    // rejected request is settled and must not keep the unresolved hint.
    const state = Array.isArray(source.requests) ? source.requests[requestIndex] : undefined
    requestIndex += 1
    const status = typeof state?.status === 'string' ? state.status.trim().toLowerCase() : ''
    if (status && status !== 'pending') continue
    const kind = (stringField(part, 'kind') || 'request').toLowerCase()
    const key = `${messageId}\u0000${kind}\u0000${stringField(part, 'body')}`
    if (seen.has(key)) continue
    seen.add(key)
    requests.push({ messageId, part })
  }
}

/**
 * Build the summary shown in the main conversation under a thread root.
 */
export function buildThreadSummary(
  root: ThreadSummaryReplySource,
  ctx: ThreadSummaryContext = {},
): ThreadSummary {
  const replies = orderThreadReplies(root.replies ?? [])
  const count = replies.length
  const repliers: string[] = []
  const seenNames = new Set<string>()
  for (const reply of replies) {
    const name = sourceName(reply)
    if (!name || seenNames.has(name)) continue
    seenNames.add(name)
    repliers.push(name)
  }
  const latestReply = replies[replies.length - 1]
  const latestName = latestReply ? sourceName(latestReply) || '成员' : ''
  const latestAt = latestReply?.at || (latestReply?.ts ? formatClock(latestReply.ts) : undefined)
  const latest = latestReply ? { name: latestName, ...(latestAt ? { at: latestAt } : {}) } : undefined

  const rootId = root.id || ctx.rootId || ''
  const roomSources = ctx.messages ?? []
  const threadSources: ThreadSummaryReplySource[] = [root, ...replies]
  // Raw room pages may carry thread replies that are not attached yet.
  const knownIds = new Set([rootId, ...namedSourceIds(replies)].filter(Boolean))
  for (const source of roomSources) {
    if (!source.threadRootId) continue
    if (rootId && source.threadRootId === rootId) threadSources.push(source)
    else if (knownIds.has(source.threadRootId)) continue
  }

  const decisionRequests = new Set<string>()
  for (const source of threadSources) collectDecisions(source, decisionRequests)
  for (const source of roomSources) collectDecisions(source, decisionRequests)

  const requests: Array<{ messageId: string; part: Record<string, unknown> }> = []
  const seenRequests = new Set<string>()
  collectRequests(root, rootId, seenRequests, requests)
  for (const reply of replies) collectRequests(reply, '', seenRequests, requests)
  for (const source of threadSources) collectRequests(source, source.id || '', seenRequests, requests)

  let pendingRequest: ThreadPendingRequest | undefined
  for (let i = requests.length - 1; i >= 0; i -= 1) {
    const entry = requests[i]!
    if (entry.messageId && decisionRequests.has(entry.messageId)) continue
    const kind = (stringField(entry.part, 'kind') || 'request').toLowerCase()
    const label = requestKindLabel(kind)
    const explicitApprover =
      stringField(entry.part, 'waitingFor') ||
      stringField(entry.part, 'approverName') ||
      stringField(entry.part, 'approver')
    let waitingName = explicitApprover
    if (!waitingName) {
      if (kind === 'handback') {
        waitingName =
          ctx.leaderName?.trim() ||
          inferApproverName(threadSources, 'leader') ||
          inferApproverName(roomSources, 'leader') ||
          'Leader'
      } else if (kind === 'final_rollup' || kind === 'proposal') {
        waitingName =
          ctx.cosName?.trim() ||
          inferApproverName(threadSources, 'cos') ||
          inferApproverName(roomSources, 'cos') ||
          'CoS'
      }
    }
    // Unknown request types cannot tell who is waiting: omit the branch.
    if (!waitingName) continue
    const waitingPhrase = /^[A-Za-z0-9_ -]+$/.test(waitingName)
      ? `等 ${waitingName} 批`
      : `等${waitingName}批`
    pendingRequest = {
      kind,
      label,
      waitingName,
      text: `${label} ${waitingPhrase}`,
    }
    break
  }

  return {
    count,
    repliers,
    ...(latest ? { latest } : {}),
    ...(pendingRequest ? { pendingRequest } : {}),
  }
}
