import type { Message as ApiMessage, MeetingSummary } from '../api/types'
import { messageText } from './messageContent'
import { formatClock } from './format'
import type {
  ChatMessage,
  Meeting,
  MeetingParticipant,
  MeetingStatus,
  MessageCard,
  MessageFrom,
} from '../types'

/**
 * Meeting view-model adapter (Stage 4 D slice).
 *
 * Maps the real hub API shapes (`api/types.ts` — `GET /meetings`,
 * `GET /meetings/{id}`, `GET /rooms/{id}/messages`) into the prototype-shaped
 * `Meeting` / `ChatMessage` view models the presentation components consume.
 * No title, participant, time or minutes value is ever fabricated here: a
 * missing field stays empty/undefined and the UI renders its empty state.
 */

/** `GET /meetings` rows may also expose optional stored minutes (not required). */
export type MeetingSource = MeetingSummary & { minutes?: string }

export interface MeetingViewContext {
  /** Resolve an agent id to its display name (from the agents store). */
  agentName?: (agentId: string) => string | undefined
  /** Real cos agent id (from the cos store), when created. */
  cosId?: string
  cosName?: string
  /** Injectable clock for the today/yesterday display bucket. */
  now?: Date
}

function pad2(value: number): string {
  return String(value).padStart(2, '0')
}

function startOfDay(date: Date): number {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime()
}

/**
 * Meeting list / card time label: same-day → `HH:mm`, yesterday →
 * `昨天 HH:mm`, earlier → `MM-DD HH:mm` (local time). Invalid or empty
 * timestamps are returned untouched so a server label is never lost.
 */
export function formatMeetingTime(ts?: string, now: Date = new Date()): string {
  if (!ts) return ''
  const value = ts.trim()
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  const clock = `${pad2(date.getHours())}:${pad2(date.getMinutes())}`
  const diffDays = Math.round((startOfDay(now) - startOfDay(date)) / 86_400_000)
  if (diffDays === 0) return clock
  if (diffDays === 1) return `昨天 ${clock}`
  return `${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ${clock}`
}

export function normalizeMeetingStatus(raw?: string): MeetingStatus {
  return ((raw ?? '').trim().toLowerCase() || 'requested') as MeetingStatus
}

function roleOf(participant: MeetingParticipant): string {
  return (participant.role ?? '').trim().toLowerCase()
}

/** Boss and CoS are implicit fixed members; only invited leaders/niuma are listed. */
export function isInvitedParticipant(participant: MeetingParticipant, cosId?: string): boolean {
  const id = participant.agentId
  if (!id || id === 'boss') return false
  const role = roleOf(participant)
  if (role === 'boss' || role === 'cos') return false
  if (cosId && id === cosId) return false
  if (!cosId && id === 'cos') return false
  return true
}

function participantDisplayName(participant: MeetingParticipant, ctx: MeetingViewContext): string {
  const role = roleOf(participant)
  return (
    participant.name?.trim() ||
    ctx.agentName?.(participant.agentId)?.trim() ||
    (role === 'cos' ? ctx.cosName?.trim() : '') ||
    participant.agentId
  )
}

function minutesOf(source: MeetingSource): string | undefined {
  const minutes = typeof source.minutes === 'string' ? source.minutes.trim() : ''
  return minutes || undefined
}

/**
 * Map one real meeting row/detail into the prototype `Meeting` view model.
 * `participantIds` only carries invited leaders/niuma; boss + CoS stay
 * implicit (the components render `你` + participants + cos name).
 */
export function toViewMeeting(source: MeetingSource, ctx: MeetingViewContext = {}): Meeting {
  const participants = (source.participants ?? [])
    .filter((participant): participant is MeetingParticipant => Boolean(participant?.agentId))
    .map((participant) => ({
      agentId: participant.agentId,
      role: roleOf(participant) || undefined,
      name: participantDisplayName(participant, ctx),
    }))
  const invited = participants.filter((participant) => isInvitedParticipant(participant, ctx.cosId))
  const participantIds: string[] = []
  for (const participant of invited) {
    if (!participantIds.includes(participant.agentId)) participantIds.push(participant.agentId)
  }
  return {
    id: source.id,
    title: source.title?.trim() ?? '',
    status: normalizeMeetingStatus(source.status),
    participantIds,
    participants,
    agenda: source.agenda?.trim() || undefined,
    roomId: source.roomId || undefined,
    projectId: source.projectId || undefined,
    issueId: source.issueId || undefined,
    createdBy: source.createdBy || undefined,
    createdAt: formatMeetingTime(source.createdAt, ctx.now),
    confirmedAt: source.confirmedAt ? formatMeetingTime(source.confirmedAt, ctx.now) : undefined,
    closedAt: source.closedAt ? formatMeetingTime(source.closedAt, ctx.now) : undefined,
    minutes: minutesOf(source),
    // `preMeetingSites` is server-internal (site restore) and intentionally not mapped.
  }
}

export function toViewMeetings(sources: MeetingSource[], ctx: MeetingViewContext = {}): Meeting[] {
  return sources.map((source) => toViewMeeting(source, ctx))
}

function participantNameMap(meeting: Meeting): Map<string, string> {
  const map = new Map<string, string>()
  for (const participant of meeting.participants ?? []) {
    map.set(participant.agentId, participant.name?.trim() || participant.agentId)
  }
  return map
}

/** Invited participant names in participantIds order (fallback: id). */
export function meetingParticipantNames(meeting: Meeting): string[] {
  const map = participantNameMap(meeting)
  return meeting.participantIds.map((id) => map.get(id) || id)
}

/** Resolved display name of one participant / initiator by agent id. */
export function meetingPersonName(meeting: Meeting, agentId?: string): string {
  if (!agentId) return ''
  if (agentId === 'boss') return '你'
  return participantNameMap(meeting).get(agentId) || agentId
}

/** Who requested the meeting (real `createdBy`, resolved to a name when available). */
export function meetingInitiatorName(meeting: Meeting): string {
  return meetingPersonName(meeting, meeting.createdBy)
}

/**
 * Leader room path that owns a pending meeting request: the initiator when it
 * is a leader, otherwise the first invited leader. `null` when no leader can
 * be resolved (caller falls back to the meeting list).
 */
export function meetingLeaderRoomPath(meeting: Meeting, cosId?: string): string | null {
  const fixed = (id?: string) =>
    !id || id === 'boss' || id === 'cos' || Boolean(cosId && id === cosId)
  const participants = meeting.participants ?? []
  let leaderId = !fixed(meeting.createdBy) ? (meeting.createdBy ?? '') : ''
  if (!leaderId) {
    const creator = participants.find((participant) => participant.agentId === meeting.createdBy)
    if (creator && !fixed(creator.agentId) && (creator.role === 'leader' || !creator.role)) {
      leaderId = creator.agentId
    }
  }
  if (!leaderId) {
    leaderId = participants.find((participant) => participant.role === 'leader' && !fixed(participant.agentId))?.agentId ?? ''
  }
  if (!leaderId) {
    leaderId =
      meeting.participantIds.find((id) => {
        const participant = participants.find((item) => item.agentId === id)
        return !fixed(id) && participant?.role !== 'niuma'
      }) ?? ''
  }
  return leaderId && !fixed(leaderId) ? `/leaders/${encodeURIComponent(leaderId)}/direct` : null
}

/**
 * Compose the locally loaded detail with the store row kept live by SSE.
 *
 * - local detail wins for normal fields (it is the freshest full fetch);
 * - a terminal store status (`closed` / `cancelled`) wins over a stale local
 *   `open`/`requested`, so a close that only landed in the store (or arrived
 *   via `meeting.updated`) is reflected immediately;
 * - a store `open` upgrade wins over a stale local `requested` (roomId etc.);
 * - missing local fields fall back to the store row.
 */
export function composeMeetingSource(
  local?: MeetingSource | null,
  store?: MeetingSummary | null,
): MeetingSource | undefined {
  if (!local && !store) return undefined
  const base: MeetingSource = { ...(local ?? store)! }
  if (!local || !store) return base
  const localStatus = normalizeMeetingStatus(local.status)
  const storeStatus = normalizeMeetingStatus(store.status)
  const storeTerminal = storeStatus === 'closed' || storeStatus === 'cancelled'
  const localTerminal = localStatus === 'closed' || localStatus === 'cancelled'
  if (storeTerminal && !localTerminal) {
    base.status = store.status
    if (store.closedAt) base.closedAt = store.closedAt
    if (store.roomId && !base.roomId) base.roomId = store.roomId
  } else if (localStatus === 'requested' && (storeStatus === 'open' || storeTerminal)) {
    base.status = store.status
    if (store.roomId) base.roomId = store.roomId
    if (store.confirmedAt && !base.confirmedAt) base.confirmedAt = store.confirmedAt
    if (store.closedAt && !base.closedAt) base.closedAt = store.closedAt
    if (storeStatus === 'open' && store.participants?.length) base.participants = store.participants
  }
  if (!base.roomId && store.roomId) base.roomId = store.roomId
  if (!base.createdAt && store.createdAt) base.createdAt = store.createdAt
  if (!base.confirmedAt && store.confirmedAt) base.confirmedAt = store.confirmedAt
  if (!base.closedAt && store.closedAt) base.closedAt = store.closedAt
  if (!base.title && store.title) base.title = store.title
  if (!base.agenda && store.agenda) base.agenda = store.agenda
  if (!base.createdBy && store.createdBy) base.createdBy = store.createdBy
  if (!base.projectId && store.projectId) base.projectId = store.projectId
  if (!base.issueId && store.issueId) base.issueId = store.issueId
  if (!base.participants?.length && store.participants?.length) base.participants = store.participants
  return base
}

/** First non-empty text of a card payload, used when a card message has no `text`. */
function cardFallbackText(message: ApiMessage): string {
  const card = message.card
  if (!card) return ''
  for (const value of [card.title, card.text, card.summary, card.why]) {
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return ''
}

function mapViewCard(message: ApiMessage): MessageCard | undefined {
  const card = message.card
  if (!card) return undefined
  const kind = (card.kind ?? '').toLowerCase()
  if (kind === 'acceptance') {
    return {
      kind: 'acceptance',
      id: card.id || message.id,
      title: card.title || cardFallbackText(message) || '验收',
      summary: typeof card.summary === 'string' ? card.summary : undefined,
      knownLimits: typeof card.knownLimits === 'string' ? card.knownLimits : undefined,
      issueId: card.issueId,
      status:
        card.status === 'approved' || card.status === 'rejected' ? card.status : 'pending',
    }
  }
  if (kind === 'approval') {
    return {
      kind: 'approval',
      id: card.id || message.id,
      title: card.title || cardFallbackText(message) || '审批',
      why: card.why || '',
      risk: card.risk || '',
      status:
        card.status === 'approved' || card.status === 'rejected' ? card.status : 'pending',
    }
  }
  if (kind === 'meeting_request') {
    return {
      kind: 'meeting_request',
      id: card.id || message.id,
      title: card.title || cardFallbackText(message) || '会议请求',
      agenda: card.agenda,
      participantIds: card.participantIds ?? [],
      meetingId: card.meetingId,
      projectId: card.projectId,
      issueId: card.issueId,
      status:
        card.status === 'confirmed' || card.status === 'declined' ? card.status : 'pending',
    }
  }
  if (kind === 'notice') {
    return { kind: 'notice', id: card.id || message.id, text: card.text || cardFallbackText(message) }
  }
  return undefined
}

export interface MessageViewContext extends MeetingViewContext {}

function authorKindOf(message: ApiMessage): string {
  const declared = (message.authorKind ?? '').trim().toLowerCase()
  if (declared) return declared
  const author = (message.author ?? '').trim()
  const lower = author.toLowerCase()
  if (lower === 'boss' || lower === 'user') return 'boss'
  if (lower === 'system') return 'system'
  if (lower === 'cos') return 'cos'
  return 'agent'
}

/** Map one real room message into the prototype timeline `ChatMessage`. */
export function toViewMessage(message: ApiMessage, ctx: MessageViewContext = {}, index = 0): ChatMessage {
  const kind = authorKindOf(message)
  const rawAuthor = (message.author ?? '').trim()
  let from: MessageFrom = 'leader'
  if (kind === 'boss') from = 'boss'
  else if (kind === 'system') from = 'system'
  else if (kind === 'cos' || (ctx.cosId && rawAuthor === ctx.cosId)) from = 'cos'

  let name = ''
  if (from === 'boss') name = '你'
  else if (from === 'system') name = '系统'
  else if (from === 'cos') {
    name = message.authorName?.trim() || ctx.cosName?.trim() || 'CoS'
  } else {
    name = message.authorName?.trim() || ctx.agentName?.(rawAuthor)?.trim() || rawAuthor || '成员'
  }
  const seed = from === 'cos' ? 'cos' : from === 'boss' ? '你' : rawAuthor || name
  const rawText = messageText(message)
  const text = rawText.trim() ? rawText : cardFallbackText(message)
  const card = mapViewCard(message)
  return {
    id: message.id || `msg-${message.seq || index}`,
    name,
    from,
    seed,
    role: from === 'boss' ? 'Boss' : from === 'cos' ? 'CoS' : '',
    text,
    ...(message.content?.length ? { content: message.content } : {}),
    ...(card ? { card } : {}),
    ...(message.images?.length ? { images: message.images } : {}),
    ...(message.reference ? { reference: message.reference } : {}),
    at: formatClock(message.ts),
    authorId: rawAuthor || undefined,
    authorKind: message.authorKind || from,
    seq: message.seq,
    ...(message.pending ? { pending: true } : {}),
    ...(message.failed ? { failed: true } : {}),
    ...(message.errorText ? { errorText: message.errorText } : {}),
    ...(message.clientRequestId ? { clientRequestId: message.clientRequestId } : {}),
  }
}

export function toViewMessages(messages: ApiMessage[], ctx: MessageViewContext = {}): ChatMessage[] {
  return messages.map((message, index) => toViewMessage(message, ctx, index))
}
