import { api } from './client'
import { asRecord, listOf, omitEmpty, pick, pickBool, pickNumber, pickString } from './normalize'
import { parseChatImages } from '../lib/chatImages'
import { parseReference } from '../lib/referenceCards'
import type {
  DecisionState,
  MeetingInfo,
  Message,
  MessageCardPayload,
  MessageContent,
  MessageContentObject,
  RequestActor,
  RequestResult,
  RequestState,
  Room,
  RoomKind,
  RoomLatestMessage,
  RoomMember,
  RoomMemberLike,
  SendMessageInput,
} from './types'

export const BOSS_AUTHOR = 'boss'

function normalizeRoomKind(raw: string): RoomKind {
  const kind = raw.toLowerCase()
  if (kind === 'acceptance' || kind.includes('accept')) return 'acceptance'
  if (kind === 'meeting' || kind.includes('meet')) return 'meeting'
  if (kind === 'boss' || kind === 'dm') return 'boss'
  // Stage 4 v7 renamed direct→leader and work→office; tolerate both.
  if (kind.includes('direct') || kind === 'leader') return 'leader'
  if (kind === 'work' || kind === 'office') return 'office'
  return kind
}

function normalizeMembers(record: Record<string, unknown>): RoomMemberLike[] {
  const members: RoomMemberLike[] = []
  for (const item of listOf(record, 'members', 'participants')) {
    if (typeof item === 'string') {
      members.push(item)
      continue
    }
    const member = asRecord(item)
    const agentId = pickString(member, 'agentId', 'agent_id')
    const role = pickString(member, 'role')
    const roleLower = (role ?? '').toLowerCase()
    const id = pickString(member, 'id', 'memberId', 'member_id')
    // M7/T7 room members are rows: keep id/agentId/role/displayName so the UI
    // can derive the Leader and @ candidates. Legacy payloads only had ids.
    if (agentId || id || role) {
      const displayName = pickString(member, 'displayName', 'display_name', 'name')
      const roomId = pickString(member, 'roomId', 'room_id')
      const joinedAt = pickString(member, 'joinedAt', 'joined_at')
      const row: RoomMember = {
        ...(id ? { id } : {}),
        ...(roomId ? { roomId } : {}),
        ...(agentId ? { agentId } : {}),
        ...(role ? { role } : {}),
        ...(displayName ? { displayName } : {}),
        ...(joinedAt ? { joinedAt } : {}),
      }
      // Boss rows have no agentId; keep them so members is complete, and legacy
      // `members.includes('boss')` checks can use the helper.
      if (roleLower === 'boss') members.push({ ...row, id: row.id ?? 'boss' })
      else if (agentId || (id && (roleLower === 'leader' || roleLower === 'niuma' || roleLower === 'cos'))) members.push(row)
    } else {
      const fallbackId = pickString(member, 'memberId', 'member_id')
      if (fallbackId) members.push(fallbackId)
    }
  }
  return members
}

/** Agent id (or legacy string id) for a room member row. */
export function roomMemberId(member: RoomMemberLike): string {
  if (typeof member === 'string') return member
  const role = (member.role ?? '').toLowerCase()
  if (role === 'boss' && !member.agentId) return member.id ?? 'boss'
  if (member.agentId) return member.agentId
  return member.id ?? ''
}

export function roomMemberRole(member: RoomMemberLike): string {
  return typeof member === 'string' ? '' : (member.role ?? '').toLowerCase()
}

export function roomMemberDisplayName(member: RoomMemberLike): string {
  return typeof member === 'string' ? '' : (member.displayName ?? '')
}

export function roomMemberIds(room: Pick<Room, 'members'> | undefined): string[] {
  return (room?.members ?? []).map(roomMemberId).filter(Boolean)
}

function normalizeRoomLatestMessage(raw: unknown): RoomLatestMessage | undefined {
  if (raw === null || raw === undefined) return undefined
  if (typeof raw !== 'object') return undefined
  const record = asRecord(raw)
  const id = pickString(record, 'id', 'messageId', 'message_id', 'msgId', 'msg_id')
  const seq = pickNumber(record, 'seq', 'sequence', 'order')
  if (!id && seq === undefined && !pickString(record, 'text', 'content')) return undefined
  return {
    id: id ?? '',
    seq: seq ?? 0,
    createdAt: pickString(record, 'createdAt', 'created_at', 'ts', 'time', 'at', 'sentAt', 'sent_at'),
    authorId: pickString(record, 'authorId', 'author_id', 'author'),
    authorName: pickString(record, 'authorName', 'author_name', 'displayName', 'display_name', 'name'),
    authorRole: pickString(record, 'authorRole', 'author_role', 'authorKind', 'author_kind'),
    kind: pickString(record, 'kind', 'type', 'messageKind', 'message_kind'),
    text: pickString(record, 'text', 'contentText', 'content_text'),
    threadRootId: pickString(record, 'threadRootId', 'thread_root_id', 'rootId', 'root_id'),
  }
}

function normalizeMeeting(raw: unknown): MeetingInfo | undefined {
  const record = asRecord(raw)
  const id = pickString(record, 'id', 'meetingId', 'meeting_id')
  if (!id) return undefined
  return {
    id,
    roomId: pickString(record, 'roomId', 'room_id') ?? '',
    leaderId: pickString(record, 'leaderId', 'leader_id'),
    issueId: pickString(record, 'issueId', 'issue_id'),
    title: pickString(record, 'title', 'name') ?? '',
    status: (pickString(record, 'status', 'state') ?? 'open').toLowerCase(),
    createdAt: pickString(record, 'createdAt', 'created_at'),
    closedAt: pickString(record, 'closedAt', 'closed_at'),
  }
}

export function normalizeRoom(payload: unknown): Room {
  const record = asRecord(payload)
  const kind = normalizeRoomKind(pickString(record, 'kind', 'type', 'roomKind', 'room_kind') ?? 'direct')
  return {
    id: pickString(record, 'id', 'roomId', 'room_id') ?? '',
    kind,
    status: (pickString(record, 'status', 'state') ?? 'open').toLowerCase(),
    agentId:
      pickString(record, 'agentId', 'agent_id', 'leaderId', 'leader_id', 'ownerId', 'owner_id') ??
      undefined,
    title: pickString(record, 'title', 'name', 'subject'),
    latestSeq: pickNumber(record, 'latestSeq', 'latest_seq', 'lastSeq', 'last_seq', 'seq') ?? 0,
    unreadCount: pickNumber(record, 'unreadCount', 'unread_count') ?? undefined,
    members: normalizeMembers(record),
    latestMessage: normalizeRoomLatestMessage(pick(record, 'latestMessage', 'latest_message')) ?? null,
    meeting: normalizeMeeting(pick(record, 'meeting')),
    issueId: pickString(record, 'issueId', 'issue_id'),
    bossRoomId: pickString(record, 'bossRoomId', 'boss_room_id'),
  }
}

const BOSS_ALIASES = new Set(['boss', 'user', 'human', 'me', 'self', '你'])

interface NormalizedAuthor {
  author: string
  authorName?: string
  authorKind?: string
}

function normalizeAuthor(record: Record<string, unknown>): NormalizedAuthor {
  const authorKind = (pickString(record, 'authorKind', 'author_kind') ?? '').toLowerCase()
  const rawAuthor = pick(record, 'author', 'authorId', 'author_id', 'sender', 'senderId', 'sender_id', 'from')
  if (rawAuthor && typeof rawAuthor === 'object') {
    const authorRecord = asRecord(rawAuthor)
    const kind = (pickString(authorRecord, 'authorKind', 'author_kind') ?? authorKind).toLowerCase()
    const author = pickString(authorRecord, 'id', 'agentId', 'agent_id', 'role') ?? BOSS_AUTHOR
    return {
      author: kind === 'boss' ? BOSS_AUTHOR : kind === 'system' ? 'system' : kind === 'cos' ? 'cos' : author,
      authorName: pickString(authorRecord, 'name', 'displayName', 'display_name'),
      authorKind: kind || undefined,
    }
  }
  const author = pickString(record, 'author', 'authorId', 'author_id', 'sender', 'senderId', 'sender_id', 'from') ?? ''
  const lower = author.toLowerCase()
  const authorName =
    pickString(record, 'authorName', 'author_name', 'senderName', 'sender_name', 'displayName', 'display_name', 'name') ??
    (BOSS_ALIASES.has(lower) ? '你' : undefined)
  const effectiveKind =
    authorKind || (BOSS_ALIASES.has(lower) ? 'boss' : lower === 'system' ? 'system' : '')
  const resolved =
    effectiveKind === 'boss'
      ? BOSS_AUTHOR
      : effectiveKind === 'system'
        ? 'system'
        : effectiveKind === 'cos'
          ? 'cos'
          : author
  return { author: resolved, authorName, authorKind: effectiveKind || undefined }
}

/** Normalize the read-only card projection; returns undefined when absent. */
export function normalizeCardPayload(payload: unknown): MessageCardPayload | undefined {
  let record: Record<string, unknown>
  if (typeof payload === 'string') {
    try {
      record = asRecord(JSON.parse(payload))
    } catch {
      return undefined
    }
  } else {
    record = asRecord(payload)
  }
  const kind = (pickString(record, 'kind', 'type', 'cardKind', 'card_kind') ?? '').toLowerCase()
  if (!kind) return undefined
  const participants = listOf(record, 'participantIds', 'participant_ids', 'participants')
    .map((item) => {
      if (typeof item === 'string') return item
      const row = asRecord(item)
      return pickString(row, 'agentId', 'agent_id', 'id')
    })
    .filter((item): item is string => Boolean(item))
  return {
    ...record,
    kind,
    id: pickString(record, 'id', 'messageId', 'message_id', 'cardId') ?? '',
    status: pickString(record, 'status', 'state') ?? undefined,
    title: pickString(record, 'title', 'action', 'name') ?? undefined,
    text: pickString(record, 'text', 'body') ?? undefined,
    why: pickString(record, 'why', 'summary', 'reason') ?? undefined,
    risk: pickString(record, 'risk', 'impact') ?? undefined,
    summary: pickString(record, 'summary', 'why') ?? undefined,
    agenda: pickString(record, 'agenda') ?? undefined,
    meetingId: pickString(record, 'meetingId', 'meeting_id') ?? undefined,
    projectId: pickString(record, 'projectId', 'project_id') ?? undefined,
    issueId: pickString(record, 'issueId', 'issue_id') ?? undefined,
    ...(participants.length ? { participantIds: participants } : {}),
  }
}

function normalizeMentions(value: unknown): string[] {
  return listOf(value).map((item) => {
    if (typeof item === 'string') return item
    const row = asRecord(item)
    return pickString(row, 'agentId', 'agent_id', 'id') ?? ''
  }).filter(Boolean)
}

/** Keep text strings and typed card objects from a message content array. */
function normalizeContent(value: unknown): MessageContent[] {
  if (!Array.isArray(value)) return []
  const parts: MessageContent[] = []
  for (const item of value) {
    if (typeof item === 'string') {
      parts.push(item)
      continue
    }
    if (item && typeof item === 'object' && !Array.isArray(item)) {
      const record = item as Record<string, unknown>
      if (typeof record.type === 'string' && record.type) {
        parts.push(record as MessageContentObject)
      }
    }
  }
  return parts
}

function normalizeActor(raw: unknown): RequestActor | undefined {
  if (!raw || typeof raw !== 'object') return undefined
  const record = asRecord(raw)
  const id = pickString(record, 'id', 'agentId', 'agent_id') ?? ''
  const name = pickString(record, 'name', 'displayName', 'display_name') ?? ''
  const role = pickString(record, 'role')
  const isBoss = record.isBoss === true || record.is_boss === true || (role ?? '').toLowerCase() === 'boss'
  if (!id && !name && !role && !isBoss) return undefined
  return {
    id,
    name,
    ...(role ? { role } : {}),
    ...(isBoss ? { isBoss: true } : {}),
  }
}

function normalizeRequestResult(raw: unknown): RequestResult | undefined {
  if (!raw || typeof raw !== 'object') return undefined
  const record = asRecord(raw)
  const label = pickString(record, 'label')
  const refId = pickString(record, 'refId', 'ref_id')
  const url = pickString(record, 'url')
  if (!label && !refId && !url) return undefined
  return {
    ...(label ? { label } : {}),
    ...(refId ? { refId } : {}),
    ...(url ? { url } : {}),
  }
}

/** Normalize one server `requests[i]` (or a 409 `details.actual`) projection. */
export function normalizeRequestState(raw: unknown): RequestState | undefined {
  if (!raw || typeof raw !== 'object') return undefined
  const record = asRecord(raw)
  const explicit = pickString(record, 'status', 'state')?.toLowerCase()
  const approveRaw = record.approve
  const status =
    explicit ||
    (typeof approveRaw === 'boolean' ? (approveRaw ? 'approved' : 'rejected') : 'pending')
  const pendingWith = normalizeActor(pick(record, 'pendingWith', 'pending_with'))
  const decidedBy = normalizeActor(pick(record, 'decidedBy', 'decided_by'))
  const decidedAt = pickString(record, 'decidedAt', 'decided_at')
  const decisionMessageId = pickString(
    record,
    'decisionMessageId',
    'decision_message_id',
    'decisionMsgId',
    'decision_msg_id',
  )
  const reason = pickString(record, 'reason', 'note')
  const result = normalizeRequestResult(pick(record, 'result'))
  return {
    status,
    ...(pendingWith ? { pendingWith } : {}),
    ...(decidedBy ? { decidedBy } : {}),
    ...(decidedAt ? { decidedAt } : {}),
    ...(decisionMessageId ? { decisionMessageId } : {}),
    ...(reason ? { reason } : {}),
    ...(result ? { result } : {}),
  }
}

/** Normalize one server `decisions[i]` summary projection. */
export function normalizeDecisionState(raw: unknown): DecisionState | undefined {
  if (!raw || typeof raw !== 'object') return undefined
  const record = asRecord(raw)
  const request = pickString(record, 'request', 'requestId', 'request_id', 'refMessageId', 'ref_message_id') ?? ''
  if (!request) return undefined
  const kind = pickString(record, 'kind')
  const title = pickString(record, 'title')
  const url = pickString(record, 'url')
  const decidedBy = normalizeActor(pick(record, 'decidedBy', 'decided_by'))
  return {
    request,
    approve: record.approve === true || record.approve === 'true' || record.approve === 1,
    ...(kind ? { kind } : {}),
    ...(title ? { title } : {}),
    ...(url ? { url } : {}),
    ...(decidedBy ? { decidedBy } : {}),
  }
}

function normalizeRequestStates(value: unknown): RequestState[] {
  return (Array.isArray(value) ? value : [])
    .map(normalizeRequestState)
    .filter((item): item is RequestState => Boolean(item))
}

function normalizeDecisionStates(value: unknown): DecisionState[] {
  return (Array.isArray(value) ? value : [])
    .map(normalizeDecisionState)
    .filter((item): item is DecisionState => Boolean(item))
}

export function normalizeMessage(payload: unknown): Message {
  const record = asRecord(payload)
  const kind = (pickString(record, 'kind', 'type', 'messageKind', 'message_kind') ?? 'text').toLowerCase()
  const { author, authorName, authorKind } = normalizeAuthor(record)
  const dataValue = pick(record, 'data', 'payload')
  let data: Record<string, unknown> = {}
  if (typeof dataValue === 'string') {
    try {
      data = asRecord(JSON.parse(dataValue))
    } catch {
      data = {}
    }
  } else {
    data = asRecord(dataValue)
  }
  // New messages carry pool references, older ones inline data URLs; both are
  // normalized to ChatImage so every renderer handles one shape.
  const images = parseChatImages(pick(data, 'images') ?? pick(data, 'image'))
  // Quoted-reference cards are stored as one canonical object under data.ref;
  // unknown/malformed shapes are ignored (the message text still renders).
  const reference = parseReference(pick(data, 'ref'))
  const requests = normalizeRequestStates(pick(record, 'requests'))
  const decisions = normalizeDecisionStates(pick(record, 'decisions'))
  const bossAuthored = pickBool(record, 'bossAuthored', 'boss_authored')
  const viewId = pickString(record, 'viewId', 'view_id') ?? pickString(data, 'viewId', 'view_id')
  const viewUrl = pickString(record, 'viewUrl', 'view_url') ?? pickString(data, 'viewUrl', 'view_url')
  return {
    id: pickString(record, 'id', 'messageId', 'message_id', 'msgId', 'msg_id') ?? '',
    seq: pickNumber(record, 'seq', 'sequence', 'order') ?? 0,
    author,
    authorName,
    authorKind,
    kind,
    content: normalizeContent(pick(record, 'content')),
    data,
    ...(images.length ? { images } : {}),
    ...(reference ? { reference } : {}),
    ...(requests.length ? { requests } : {}),
    ...(decisions.length ? { decisions } : {}),
    ...(bossAuthored !== undefined ? { bossAuthored } : {}),
    ...(viewId ? { viewId } : {}),
    ...(viewUrl ? { viewUrl } : {}),
    card: normalizeCardPayload(pick(record, 'card')),
    mentions: normalizeMentions(pick(record, 'mentions')),
    ts: pickString(record, 'ts', 'createdAt', 'created_at', 'time', 'at', 'sentAt', 'sent_at'),
    threadRootId: pickString(record, 'threadRootId', 'thread_root_id', 'rootId', 'root_id'),
    clientRequestId: pickString(record, 'clientRequestId', 'client_request_id', 'clientMsgId', 'client_msg_id'),
  }
}

function normalizeRoomSummary(entry: unknown): Room {
  const record = asRecord(entry)
  const nested = asRecord(pick(record, 'room'))
  if (Object.keys(nested).length) {
    const room = normalizeRoom(nested)
    const summaryMembers = listOf(record, 'members')
    const latestRaw = pick(record, 'latestMessage', 'latest_message')
    return {
      ...room,
      latestSeq: pickNumber(record, 'latestSeq', 'latest_seq') ?? room.latestSeq,
      unreadCount: pickNumber(record, 'unreadCount', 'unread_count') ?? room.unreadCount,
      ...(summaryMembers.length ? { members: normalizeMembers(record) } : {}),
      ...(latestRaw !== undefined
        ? { latestMessage: normalizeRoomLatestMessage(latestRaw) ?? null }
        : {}),
    }
  }
  return normalizeRoom(entry)
}

export async function listRooms(agentId?: string): Promise<Room[]> {
  const data = await api.get<unknown>('/rooms', { query: agentId ? { agentId } : undefined })
  return listOf(data, 'rooms', 'items', 'list')
    .map(normalizeRoomSummary)
    .filter((room) => Boolean(room.id))
}

export async function getRoom(id: string): Promise<Room> {
  const data = await api.get<unknown>(`/rooms/${encodeURIComponent(id)}`)
  const record = asRecord(data)
  const nested = asRecord(pick(record, 'room'))
  const base = normalizeRoom(Object.keys(nested).length ? nested : data)
  const members = listOf(record, 'members')
  // For leader/acceptance rooms the owner is the member with role=leader.
  // Boss has no agentId and cos is also a member, so never "first agentId".
  const leaderMember = members
    .map((member) => asRecord(member))
    .find((member) => (pickString(member, 'role') ?? '').toLowerCase() === 'leader' && pickString(member, 'agentId', 'agent_id'))
  const agentId = pickString(leaderMember ?? {}, 'agentId', 'agent_id')
  const memberIds = normalizeMembers(record)
  const latestSeq = pickNumber(record, 'latestSeq', 'latest_seq')
  return {
    ...base,
    latestSeq: latestSeq ?? base.latestSeq,
    unreadCount: pickNumber(record, 'unreadCount', 'unread_count') ?? base.unreadCount,
    members: memberIds.length ? memberIds : base.members,
    agentId: base.agentId ?? agentId,
  }
}

export interface MessagePage {
  messages: Message[]
  latestSeq: number
  room?: Room
  /** First unread seq computed by an unpositioned newest-page load (0/absent: none). */
  unreadFromSeq?: number
}

export interface ListMessagesOptions {
  afterSeq?: number
  beforeSeq?: number
  aroundSeq?: number
  aroundMessageId?: string
  threadRootId?: string
  limit?: number
}

export async function listMessages(
  roomId: string,
  options: ListMessagesOptions = {},
): Promise<MessagePage> {
  const query: Record<string, string | number> = { limit: options.limit ?? 50 }
  // Only send positional parameters the caller actually supplied; afterSeq=0
  // is the server default (omit it to keep the first-page URL clean).
  if (options.afterSeq !== undefined && options.afterSeq > 0) query.afterSeq = options.afterSeq
  if (options.beforeSeq !== undefined && options.beforeSeq > 0) query.beforeSeq = options.beforeSeq
  if (options.aroundSeq !== undefined && options.aroundSeq > 0) query.aroundSeq = options.aroundSeq
  if (options.aroundMessageId) query.aroundMessageId = options.aroundMessageId
  if (options.threadRootId) query.threadRootId = options.threadRootId
  const data = await api.get<unknown>(`/rooms/${encodeURIComponent(roomId)}/messages`, { query })
  const messages = listOf(data, 'messages', 'items', 'list')
    .map(normalizeMessage)
    .filter((message) => Boolean(message.id) || message.seq > 0)
  const record = asRecord(data)
  const roomRecord = asRecord(pick(record, 'room'))
  const latestSeq =
    pickNumber(record, 'latestSeq', 'latest_seq') ??
    pickNumber(roomRecord, 'latestSeq', 'latest_seq') ??
    messages.reduce((max, message) => Math.max(max, message.seq), 0)
  const unreadFromSeq = pickNumber(record, 'unreadFromSeq', 'unread_from_seq')
  return {
    messages,
    latestSeq,
    ...(unreadFromSeq !== undefined ? { unreadFromSeq } : {}),
    room: Object.keys(roomRecord).length ? normalizeRoom(roomRecord) : undefined,
  }
}

function extractMessage(payload: unknown): Message | undefined {
  const record = asRecord(payload)
  const single = pick(record, 'message')
  if (single) return normalizeMessage(single)
  const messages = listOf(record, 'messages')
  if (messages.length) return normalizeMessage(messages[messages.length - 1])
  if (pickString(record, 'id', 'messageId', 'message_id') && pick(record, 'seq', 'kind', 'content')) {
    return normalizeMessage(record)
  }
  return undefined
}

/** Boss speech / decision. The caller supplies the idempotency key. */
export async function sendMessage(roomId: string, input: SendMessageInput): Promise<Message | undefined> {
  const body = omitEmpty({
    kind: input.kind,
    content: input.content,
    data: input.data,
    mentions: input.mentions,
    threadRootId: input.threadRootId,
    clientRequestId: input.clientRequestId,
    viewId: input.viewId,
    viewUrl: input.viewUrl,
  })
  const data = await api.post<unknown>(`/rooms/${encodeURIComponent(roomId)}/messages`, {
    body,
    timeoutMs: 25_000,
  })
  return extractMessage(data)
}

export interface RequestDecisionInput {
  /** Request message id (`decision.request`). */
  request: string
  approve: boolean
  /** Rejection reason (required by the Hub for approve=false). */
  reason?: string
  clientRequestId?: string
}

/**
 * Boss approves/rejects a request via POST /rooms/{id}/messages with a
 * `{type:'decision'}` content part. Rejection puts the reason text after the
 * decision part in the same content array; approval sends only the decision.
 */
export function sendRequestDecision(
  roomId: string,
  input: RequestDecisionInput,
): Promise<Message | undefined> {
  const decision: MessageContentObject = { type: 'decision', request: input.request, approve: input.approve }
  const reason = input.reason?.trim()
  const content: MessageContent[] =
    input.approve ? [decision] : [decision, ...(reason ? [reason] : [])]
  return sendMessage(roomId, {
    kind: 'text',
    content,
    clientRequestId: input.clientRequestId,
  })
}

export interface DecisionInput {
  refMessageId: string
  decision: 'approved' | 'rejected'
  note?: string
  clientRequestId?: string
}

export function sendDecision(roomId: string, input: DecisionInput): Promise<Message | undefined> {
  const data = omitEmpty({
    refMessageId: input.refMessageId,
    decision: input.decision,
    note: input.note,
  })
  return sendMessage(roomId, {
    kind: 'decision',
    content: input.note ? [input.note] : undefined,
    data,
    clientRequestId: input.clientRequestId,
  })
}

export async function closeRoom(roomId: string): Promise<Room | undefined> {
  const data = await api.post<unknown>(`/rooms/${encodeURIComponent(roomId)}/close`)
  const record = asRecord(data)
  const nested = asRecord(pick(record, 'room'))
  const room = normalizeRoom(Object.keys(nested).length ? nested : data)
  return room.id ? room : undefined
}
