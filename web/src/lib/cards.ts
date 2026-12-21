import { asRecord, listOf, pick, pickString } from '../api/normalize'
import type { ChatMessage, DecisionInfo, Message } from '../api/types'
import type {
  AcceptanceCard as ViewAcceptanceCard,
  ApprovalCard as ViewApprovalCard,
  MeetingRequestCard as ViewMeetingRequestCard,
  MessageCard as ViewMessageCard,
  NoticeCard as ViewNoticeCard,
} from '../types'

/**
 * Card rendering helpers (D3 §2.5).
 *
 * Card payloads live in `message.data`; the frontend derives decided/pending
 * state from decision messages in the same timeline (D6 §7.5: 卡片状态前端派生).
 */

export interface CardDecision {
  status: 'pending' | 'sending' | 'decided' | 'failed'
  decision?: 'approved' | 'rejected' | string
  note?: string
  /** Local timeline message id when the decision is still optimistic. */
  localMessageId?: string
  errorText?: string
}

export function bossAuthor(message: Pick<Message, 'author' | 'authorName'>): boolean {
  const author = message.author.toLowerCase()
  if (['boss', 'user', 'human', 'me'].includes(author)) return true
  return message.authorName === '你'
}

export function messageAuthorName(message: Message, agentName?: string, agentId?: string): string {
  if (bossAuthor(message)) return '你'
  if (message.author === 'system') return '系统'
  if (message.authorName) return message.authorName
  if (agentId && message.author === agentId) return agentName ?? 'leader'
  if (agentName && (message.author === agentName || message.author === 'leader')) return agentName
  return agentName ?? message.author ?? 'leader'
}

export function messageRole(message: Message): string {
  if (bossAuthor(message)) return 'boss'
  if (message.author === 'system') return 'system'
  return 'leader'
}

function dataOf(message: Message): Record<string, unknown> {
  return asRecord(message.data)
}

function textOf(record: Record<string, unknown>, ...keys: string[]): string {
  const value = pick(record, ...keys)
  if (typeof value === 'string') return value.trim()
  if (typeof value === 'number') return String(value)
  return ''
}

export interface ApprovalCardView {
  action: string
  summary: string
  risk: string
  options: string[]
  expiresAt?: string
}

export function approvalCardView(message: Message): ApprovalCardView {
  const data = dataOf(message)
  return {
    action: textOf(data, 'action', 'title', 'summary') || message.text,
    summary: textOf(data, 'summary', 'why', 'reason', 'detail', 'description'),
    risk: textOf(data, 'risk', 'impact', 'consequence'),
    options: normalizeStringList(pick(data, 'options', 'choices') ?? []),
    expiresAt: pickString(data, 'expiresAt', 'expires_at'),
  }
}

export interface NoticeCardView {
  text: string
  level?: string
}

export function noticeCardView(message: Message): NoticeCardView {
  const data = dataOf(message)
  return {
    text: textOf(data, 'summary', 'text', 'message', 'body') || message.text,
    level: pickString(data, 'level', 'severity', 'tone'),
  }
}

export interface AcceptanceEvidenceItem {
  label: string
  href?: string
}

export interface AcceptanceCardView {
  title: string
  summary: string
  howVerified: string[]
  evidence: AcceptanceEvidenceItem[]
  knownLimits: string
  requirementId?: string
  requirementIds?: string[]
  branch?: string
  commit?: string
  note?: string
}

export function acceptanceCardView(message: Message): AcceptanceCardView {
  const data = dataOf(message)
  const howVerifiedRaw = pick(data, 'howVerified', 'how_verified', 'verify', 'verification', 'steps')
  const howVerified =
    typeof howVerifiedRaw === 'string'
      ? howVerifiedRaw
          .split(/\n+/)
          .map((line) => line.trim())
          .filter(Boolean)
      : normalizeStringList(howVerifiedRaw)
  return {
    title:
      textOf(data, 'title', 'requirementTitle', 'requirement_title') ||
      textOf(data, 'summary') ||
      message.text ||
      '验收',
    summary: textOf(data, 'summary', 'what', 'description') || message.text,
    howVerified,
    evidence: normalizeEvidence(pick(data, 'evidence', 'artifacts') ?? []),
    knownLimits: textOf(data, 'knownLimits', 'known_limits', 'limits', 'limitations'),
    requirementId: pickString(data, 'requirementId', 'requirement_id'),
    requirementIds: normalizeStringList(pick(data, 'requirementIds', 'requirement_ids') ?? []),
    branch: pickString(data, 'branch'),
    commit: pickString(data, 'commit'),
    note: pickString(data, 'note', 'decisionNote', 'decision_note'),
  }
}

export function normalizeStringList(value: unknown): string[] {
  const items = Array.isArray(value) ? value : listOf(value, 'items', 'list', 'values')
  const result: string[] = []
  for (const item of items) {
    if (typeof item === 'string') {
      if (item.trim()) result.push(item.trim())
      continue
    }
    const record = asRecord(item)
    const label = pickString(record, 'label', 'text', 'title', 'name', 'value', 'step', 'command', 'cmd')
    if (label) result.push(label)
  }
  return result
}

export function normalizeEvidence(value: unknown): AcceptanceEvidenceItem[] {
  const items = Array.isArray(value) ? value : listOf(value, 'items', 'list')
  const result: AcceptanceEvidenceItem[] = []
  for (const item of items) {
    if (typeof item === 'string') {
      const label = item.trim()
      if (!label) continue
      result.push({ label, href: /^https?:\/\//i.test(label) ? label : undefined })
      continue
    }
    const record = asRecord(item)
    const label =
      pickString(record, 'label', 'text', 'title', 'name', 'value', 'path', 'url', 'commit') ?? ''
    const href = pickString(record, 'href', 'url', 'link')
    if (label || href) result.push({ label: label || href || '', href: href ?? (/^https?:\/\//i.test(label) ? label : undefined) })
  }
  return result
}

/**
 * Resolve one card's decision state from the room timeline.
 * Pending/failed optimistic decisions are surfaced so the card can retry.
 */
export function resolveCardDecision(cardMessageId: string, messages: ChatMessage[]): CardDecision {
  let confirmed: DecisionInfo | undefined
  let sending: ChatMessage | undefined
  let failed: ChatMessage | undefined

  for (const message of messages) {
    if (message.kind !== 'decision') continue
    const data = asRecord(message.data)
    const ref = pickString(data, 'refMessageId', 'ref_message_id', 'cardMessageId', 'card_message_id', 'messageId')
    if (ref !== cardMessageId) continue
    if (message.pending) sending = message
    else if (message.failed) failed = message
    else if (!confirmed) {
      confirmed = {
        refMessageId: cardMessageId,
        decision: pickString(data, 'decision', 'result', 'verdict') ?? '',
        note: pickString(data, 'note', 'reason', 'text') ?? (message.text || undefined),
        messageId: message.id,
      }
    }
  }

  if (confirmed) {
    return { status: 'decided', decision: confirmed.decision, note: confirmed.note }
  }
  if (sending) return { status: 'sending', localMessageId: sending.id }
  if (failed) {
    return {
      status: 'failed',
      localMessageId: failed.id,
      errorText: failed.errorText ?? '裁决发送失败',
    }
  }
  // Fall back to the card payload status when the hub projects it there.
  return { status: 'pending' }
}

/** Index decisions for a whole room: cardMessageId → decision info. */
export function decisionsForRoom(messages: ChatMessage[]): Map<string, CardDecision> {
  const index = new Map<string, CardDecision>()
  for (const message of messages) {
    if (message.kind !== 'decision') continue
    const data = asRecord(message.data)
    const ref = pickString(data, 'refMessageId', 'ref_message_id', 'cardMessageId', 'card_message_id', 'messageId')
    if (!ref) continue
    const current = index.get(ref)
    if (current?.status === 'decided') continue
    if (message.pending) index.set(ref, { status: 'sending', localMessageId: message.id })
    else if (message.failed) {
      index.set(ref, { status: 'failed', localMessageId: message.id, errorText: message.errorText })
    } else {
      index.set(ref, {
        status: 'decided',
        decision: pickString(data, 'decision', 'result', 'verdict') ?? '',
        note: pickString(data, 'note', 'reason') ?? (message.text || undefined),
        localMessageId: message.id,
      })
    }
  }
  return index
}

export function isDecisionApproved(decision: string | undefined): boolean {
  const value = (decision ?? '').toLowerCase()
  return value === 'approved' || value === 'accept' || value === 'accepted' || value === 'pass' || value === 'passed' || value === '通过'
}

export function isDecisionRejected(decision: string | undefined): boolean {
  const value = (decision ?? '').toLowerCase()
  return value === 'rejected' || value === 'reject' || value === 'declined' || value === '打回'
}


/* -------------------------------------------------------------------------- */
/* CR-004: API message → prototype card view                                   */
/* -------------------------------------------------------------------------- */

/**
 * Map canonical message kinds to the prototype card kinds.
 * `approval_request` (canonical message kind) renders as the `approval` card.
 */
export function cardKindOf(message: Pick<Message, 'kind' | 'card'>): ViewMessageCard['kind'] | undefined {
  const kind = (message.card?.kind ?? message.kind ?? '').toLowerCase()
  if (kind === 'approval' || kind === 'approval_request') return 'approval'
  if (kind === 'notice') return 'notice'
  if (kind === 'meeting_request') return 'meeting_request'
  if (kind === 'acceptance') return 'acceptance'
  return undefined
}

/** View author type used by `MessageBubble` / leader lists. */
export function messageFromOf(message: Pick<Message, 'author' | 'authorKind' | 'authorName'>): 'boss' | 'secretary' | 'leader' | 'system' {
  const kind = (message.authorKind ?? '').toLowerCase()
  const author = (message.author ?? '').toLowerCase()
  if (kind === 'boss' || author === 'boss' || message.authorName === '你') return 'boss'
  if (kind === 'secretary' || author === 'secretary') return 'secretary'
  if (kind === 'system' || author === 'system') return 'system'
  return 'leader'
}

function normalizedStatus(raw: unknown): string {
  return String(raw ?? '').trim().toLowerCase()
}

function decisionForCard(cardId: string, messages: ChatMessage[]): string | undefined {
  const info = resolveCardDecision(cardId, messages)
  if (info.status === 'decided' && info.decision) return info.decision
  return undefined
}

function approvalStatus(raw: unknown, cardId: string, messages: ChatMessage[]): ViewApprovalCard['status'] {
  const status = normalizedStatus(raw)
  if (status === 'approved' || status === 'accept' || status === 'accepted') return 'approved'
  if (status === 'rejected' || status === 'reject' || status === 'declined') return 'rejected'
  if (status === 'pending') return 'pending'
  const decision = decisionForCard(cardId, messages)
  if (decision) return isDecisionRejected(decision) ? 'rejected' : 'approved'
  return 'pending'
}

function acceptanceStatus(raw: unknown, cardId: string, messages: ChatMessage[]): ViewAcceptanceCard['status'] {
  const status = normalizedStatus(raw)
  if (status === 'approved' || status === 'accept' || status === 'accepted' || status === 'passed') return 'approved'
  if (status === 'rejected' || status === 'reject' || status === 'declined') return 'rejected'
  if (status === 'withdrawn' || status === 'withdraw') return 'withdrawn'
  if (status === 'superseded' || status === 'supersede') return 'superseded'
  if (status === 'pending' || status === 'submitted') return 'pending'
  const decision = decisionForCard(cardId, messages)
  if (decision) return isDecisionRejected(decision) ? 'rejected' : 'approved'
  return 'pending'
}

function meetingRequestStatus(raw: unknown): ViewMeetingRequestCard['status'] {
  const status = normalizedStatus(raw)
  if (status === 'confirmed' || status === 'open') return 'confirmed'
  if (status === 'declined' || status === 'cancelled' || status === 'canceled' || status === 'closed') return 'declined'
  return 'pending'
}

function payloadRecord(message: Message): Record<string, unknown> {
  return asRecord(message.card)
}

/**
 * Project one API message into the prototype `MessageCard` union.
 * Prefers the backend `card` projection (CR-004) and falls back to `data`
 * + timeline decisions for hubs that have not started sending `card` yet.
 * Returns undefined for plain messages.
 */
export function messageCardView(message: Message, messages: ChatMessage[] = []): ViewMessageCard | undefined {
  const kind = cardKindOf(message)
  if (!kind) return undefined
  const payload = payloadRecord(message)
  const data = dataOf(message)
  const id = pickString(payload, 'id', 'messageId', 'message_id') || message.id

  if (kind === 'notice') {
    const view = noticeCardView(message)
    const card: ViewNoticeCard = {
      kind: 'notice',
      id,
      text: pickString(payload, 'text', 'title', 'summary') || view.text || message.text || '',
    }
    return card
  }

  if (kind === 'approval') {
    const view = approvalCardView(message)
    const card: ViewApprovalCard = {
      kind: 'approval',
      id,
      title: pickString(payload, 'title', 'action') || view.action || message.text || '审批',
      why: pickString(payload, 'why', 'summary', 'detail') || view.summary || '',
      risk: pickString(payload, 'risk', 'impact') || view.risk || '',
      status: approvalStatus(payload.status, id, messages),
    }
    return card
  }

  if (kind === 'meeting_request') {
    const rawParticipants = pick(payload, 'participantIds', 'participant_ids') ?? pick(data, 'participantIds', 'participant_ids')
    const participantIds = normalizeStringList(rawParticipants)
    const card: ViewMeetingRequestCard = {
      kind: 'meeting_request',
      id,
      title: pickString(payload, 'title') || textOf(data, 'title') || message.text || '会议请求',
      agenda: pickString(payload, 'agenda') || textOf(data, 'agenda') || undefined,
      participantIds,
      meetingId: pickString(payload, 'meetingId', 'meeting_id') || pickString(data, 'meetingId', 'meeting_id') || undefined,
      projectId: pickString(payload, 'projectId', 'project_id') || pickString(data, 'projectId', 'project_id') || undefined,
      requirementId:
        pickString(payload, 'requirementId', 'requirement_id') || pickString(data, 'requirementId', 'requirement_id') || undefined,
      status: meetingRequestStatus(payload.status),
    }
    return card
  }

  /* acceptance */
  const view = acceptanceCardView(message)
  const howVerifiedRaw = pick(payload, 'howVerified', 'how_verified') ?? pick(data, 'howVerified', 'how_verified')
  const howVerified = typeof howVerifiedRaw === 'string'
    ? howVerifiedRaw
    : normalizeStringList(howVerifiedRaw)
  const evidenceRaw = pick(payload, 'evidence', 'artifacts') ?? pick(data, 'evidence', 'artifacts')
  const roundRaw = pick(payload, 'round') ?? pick(data, 'round')
  const requirementIds = normalizeStringList(
    pick(payload, 'requirementIds', 'requirement_ids') ?? pick(data, 'requirementIds', 'requirement_ids') ?? [],
  )
  const card: ViewAcceptanceCard = {
    kind: 'acceptance',
    id,
    title:
      pickString(payload, 'title') ||
      textOf(data, 'title', 'requirementTitle', 'requirement_title') ||
      view.title ||
      '验收',
    summary: pickString(payload, 'summary') || view.summary || '',
    howVerified: howVerified.length ? howVerified : view.howVerified,
    evidence: evidenceRaw !== undefined ? normalizeEvidence(evidenceRaw) : view.evidence,
    knownLimits:
      pickString(payload, 'knownLimits', 'known_limits') || view.knownLimits || '',
    branch: pickString(payload, 'branch') || view.branch || undefined,
    round: typeof roundRaw === 'number' ? roundRaw : Number.isFinite(Number(roundRaw)) && roundRaw !== undefined ? Number(roundRaw) : undefined,
    requirementId:
      pickString(payload, 'requirementId', 'requirement_id') || view.requirementId || undefined,
    requirementIds: requirementIds.length ? requirementIds : view.requirementIds,
    status: acceptanceStatus(payload.status, id, messages),
    note: pickString(payload, 'note') || view.note || undefined,
  }
  return card
}
