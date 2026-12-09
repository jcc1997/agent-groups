import { api } from './client'
import { asRecord, listOf, omitEmpty, pick, pickNumber, pickString } from './normalize'
import type { MeetingInfo, Message, Room, RoomKind, SendMessageInput } from './types'

export const BOSS_AUTHOR = 'boss'

function normalizeRoomKind(raw: string): RoomKind {
  const kind = raw.toLowerCase()
  if (kind === 'acceptance' || kind.includes('accept')) return 'acceptance'
  if (kind === 'meeting' || kind.includes('meet')) return 'meeting'
  if (kind.includes('direct') || kind === 'boss' || kind === 'dm' || kind === 'leader' || kind === 'work') {
    return 'direct'
  }
  return kind
}

function normalizeMembers(record: Record<string, unknown>): string[] {
  const members: string[] = []
  for (const item of listOf(record, 'members', 'participants')) {
    if (typeof item === 'string') {
      members.push(item)
      continue
    }
    const member = asRecord(item)
    const agentId = pickString(member, 'agentId', 'agent_id')
    const role = (pickString(member, 'role') ?? '').toLowerCase()
    const id = agentId ?? pickString(member, 'id', 'memberId', 'member_id')
    if (id && (agentId || role === 'boss' || role === 'leader' || role === 'niuma')) members.push(id)
  }
  return members
}

function normalizeMeeting(raw: unknown): MeetingInfo | undefined {
  const record = asRecord(raw)
  const id = pickString(record, 'id', 'meetingId', 'meeting_id')
  if (!id) return undefined
  return {
    id,
    roomId: pickString(record, 'roomId', 'room_id') ?? '',
    leaderId: pickString(record, 'leaderId', 'leader_id'),
    requirementId: pickString(record, 'requirementId', 'requirement_id'),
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
    members: normalizeMembers(record),
    meeting: normalizeMeeting(pick(record, 'meeting')),
  }
}

const BOSS_ALIASES = new Set(['boss', 'user', 'human', 'me', 'self', '你'])

function normalizeAuthor(record: Record<string, unknown>): { author: string; authorName?: string } {
  const authorKind = (pickString(record, 'authorKind', 'author_kind') ?? '').toLowerCase()
  const rawAuthor = pick(record, 'author', 'authorId', 'author_id', 'sender', 'senderId', 'sender_id', 'from')
  if (rawAuthor && typeof rawAuthor === 'object') {
    const authorRecord = asRecord(rawAuthor)
    const kind = (pickString(authorRecord, 'authorKind', 'author_kind') ?? authorKind).toLowerCase()
    const author = pickString(authorRecord, 'id', 'agentId', 'agent_id', 'role') ?? BOSS_AUTHOR
    return {
      author: kind === 'boss' ? BOSS_AUTHOR : kind === 'system' ? 'system' : author,
      authorName: pickString(authorRecord, 'name', 'displayName', 'display_name'),
    }
  }
  const author = pickString(record, 'author', 'authorId', 'author_id', 'sender', 'senderId', 'sender_id', 'from') ?? ''
  const lower = author.toLowerCase()
  const authorName =
    pickString(record, 'authorName', 'author_name', 'senderName', 'sender_name', 'displayName', 'display_name', 'name') ??
    (BOSS_ALIASES.has(lower) ? '你' : undefined)
  const resolved =
    authorKind === 'boss' || BOSS_ALIASES.has(lower)
      ? BOSS_AUTHOR
      : authorKind === 'system' || lower === 'system'
        ? 'system'
        : author
  return { author: resolved, authorName }
}

export function normalizeMessage(payload: unknown): Message {
  const record = asRecord(payload)
  const kind = (pickString(record, 'kind', 'type', 'messageKind', 'message_kind') ?? 'text').toLowerCase()
  const { author, authorName } = normalizeAuthor(record)
  const dataValue = pick(record, 'data', 'card', 'payload')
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
  return {
    id: pickString(record, 'id', 'messageId', 'message_id', 'msgId', 'msg_id') ?? '',
    seq: pickNumber(record, 'seq', 'sequence', 'order') ?? 0,
    author,
    authorName,
    kind,
    text:
      pickString(record, 'text', 'content', 'body', 'message') ??
      (kind === 'text' ? '' : pickString(data, 'summary', 'title', 'action') ?? ''),
    data,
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
    return { ...room, latestSeq: pickNumber(record, 'latestSeq', 'latest_seq') ?? room.latestSeq }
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
  const agentMember = members
    .map((member) => asRecord(member))
    .find((member) => pickString(member, 'agentId', 'agent_id'))
  const agentId = pickString(agentMember ?? {}, 'agentId', 'agent_id')
  const memberIds = normalizeMembers(record)
  const latestSeq = pickNumber(record, 'latestSeq', 'latest_seq')
  return {
    ...base,
    latestSeq: latestSeq ?? base.latestSeq,
    members: memberIds.length ? memberIds : base.members,
    agentId: base.agentId ?? agentId,
  }
}

export interface MessagePage {
  messages: Message[]
  latestSeq: number
  room?: Room
}

export async function listMessages(
  roomId: string,
  options: { afterSeq?: number; limit?: number } = {},
): Promise<MessagePage> {
  const data = await api.get<unknown>(`/rooms/${encodeURIComponent(roomId)}/messages`, {
    query: { afterSeq: options.afterSeq, limit: options.limit ?? 100 },
  })
  const messages = listOf(data, 'messages', 'items', 'list')
    .map(normalizeMessage)
    .filter((message) => Boolean(message.id) || message.seq > 0)
  const record = asRecord(data)
  const roomRecord = asRecord(pick(record, 'room'))
  const latestSeq =
    pickNumber(record, 'latestSeq', 'latest_seq') ??
    pickNumber(roomRecord, 'latestSeq', 'latest_seq') ??
    messages.reduce((max, message) => Math.max(max, message.seq), 0)
  return {
    messages,
    latestSeq,
    room: Object.keys(roomRecord).length ? normalizeRoom(roomRecord) : undefined,
  }
}

function extractMessage(payload: unknown): Message | undefined {
  const record = asRecord(payload)
  const single = pick(record, 'message')
  if (single) return normalizeMessage(single)
  const messages = listOf(record, 'messages')
  if (messages.length) return normalizeMessage(messages[messages.length - 1])
  if (pickString(record, 'id', 'messageId', 'message_id') && pick(record, 'seq', 'kind', 'text')) {
    return normalizeMessage(record)
  }
  return undefined
}

/** Boss speech / decision. The caller supplies the idempotency key. */
export async function sendMessage(roomId: string, input: SendMessageInput): Promise<Message | undefined> {
  const body = omitEmpty({
    kind: input.kind,
    text: input.text,
    data: input.data,
    threadRootId: input.threadRootId,
    clientRequestId: input.clientRequestId,
  })
  const data = await api.post<unknown>(`/rooms/${encodeURIComponent(roomId)}/messages`, {
    body,
    timeoutMs: 25_000,
  })
  return extractMessage(data)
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
    text: input.note ?? '',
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
