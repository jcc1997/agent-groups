// 模块：rooms。房间域：房间 / 成员 / 消息 / 线程 / 水位 / 闸门。
//
// 规则来源：docs/mvp.md 第三部分（5.1）、docs/design.md §13 与附录 A/B、
// docs/td-runtime.md §2–§3。这里只做房间域的规则与落库，不碰 socket / 进程。
//
// 三条时间线约定：
//   - 房间层一条时间线，每条线程各自一条时间线，seq 都从 1 连续递增；
//   - 水位按 scope 分开存：`room:<roomId>` / `thread:<threadId>`；
//   - 闸门只约束 agent（leader / niuma）：在哪个 scope 发言，就要先追平那个 scope。
//
// 线程只允许工作房间（kind === 'work'，见 docs/design.md §13 与契约
// `threadsEnabled = (kind === 'work')`）。会议 / 直聊 / 多 leader / 验收都不开线程。

import { randomUUID } from 'node:crypto'
import type { Store } from '../../platform/store.ts'
import type {
  Id,
  Member,
  MemberRole,
  Message,
  Room,
  RoomKind,
  RoomStatus,
  Thread,
  Timestamp,
} from '../../platform/contracts.ts'

export const MODULE_NAME = 'rooms'

/** 五类房间。 */
export const ROOM_KINDS = ['meeting', 'work', 'direct', 'acceptance', 'multi_leader'] as const
export const MEMBER_ROLES = ['boss', 'leader', 'niuma'] as const
export const ROOM_STATUSES = ['open', 'closing', 'closed'] as const

/** 读一批最多 10 条（docs/td-runtime.md D12）。 */
export const MAX_READ_LIMIT = 10

/** 只有工作房间（办公室）有线程。 */
export function threadsEnabled(kind: RoomKind): boolean {
  return kind === 'work'
}

export function roomScope(roomId: Id): string {
  return `room:${roomId}`
}

export function threadScope(threadId: Id): string {
  return `thread:${threadId}`
}

function parseScope(scope: string): { type: 'room' | 'thread'; id: Id } | null {
  if (typeof scope !== 'string') return null
  if (scope.startsWith('room:') && scope.length > 'room:'.length) {
    return { type: 'room', id: scope.slice('room:'.length) }
  }
  if (scope.startsWith('thread:') && scope.length > 'thread:'.length) {
    return { type: 'thread', id: scope.slice('thread:'.length) }
  }
  return null
}

export type RoomFailureCode =
  | 'BAD_KIND'
  | 'BAD_TITLE'
  | 'BAD_ROLE'
  | 'BAD_ARG'
  | 'BAD_MENTION'
  | 'BAD_REFERENCE'
  | 'BAD_THREAD_ROOT'
  | 'BAD_SCOPE'
  | 'UNKNOWN_ROOM'
  | 'UNKNOWN_MEMBER'
  | 'UNKNOWN_THREAD'
  | 'NOT_MEMBER'
  | 'DUPLICATE_MEMBER'
  | 'ROOM_CLOSED'
  | 'ROOM_CLOSING'
  | 'THREADS_NOT_ALLOWED'
  | 'GATE_NOT_CAUGHT_UP'

/** 结构化失败：`{ ok:false, code, message, hint? }`（docs/td-runtime.md D15）。 */
export interface RoomFailure {
  ok: false
  code: RoomFailureCode
  message: string
  hint?: string
  scope?: string
  scopeType?: 'room' | 'thread'
  latestSeq?: number
  yourSeq?: number
  /** 缺多少条。 */
  missing?: number
  /** 缺的具体 seq 列表（连续区间：yourSeq+1 … latestSeq）。 */
  missingSeqs?: number[]
}

export type RoomOk<T extends object> = { ok: true } & T
export type RoomResult<T extends object> = RoomOk<T> | RoomFailure

export interface CreateRoomInput {
  kind: RoomKind
  title: string
  requirementId?: Id
}

export interface AddMemberInput {
  role: MemberRole
  displayName: string
  /** boss 不能绑定 agent；leader / niuma 可选（M1 骨架允许先建成员后绑会话）。 */
  agentId?: Id
}

export interface SayInput {
  roomId: Id
  /** 成员 id（members.id），不是 agent id。 */
  authorId: Id
  text: string
  mentions?: Id[]
  reference?: Id
  /** 有值表示线程消息；必须是本房间的房间层消息 id。 */
  threadRootId?: Id
}

export interface ReadInput {
  roomId: Id
  memberId: Id
  threadId?: Id
  rootMessageId?: Id
  afterSeq?: number
  limit?: number
}

export interface ReadPayload {
  scope: 'room' | 'thread'
  roomId: Id
  threadId: Id | null
  rootMessageId: Id | null
  messages: Message[]
  nextAfterSeq: number
  latestSeq: number
  yourSeq: number
  hasMore: boolean
  hint: string | null
}

export interface GateInput {
  roomId: Id
  memberId: Id
  threadId?: Id
  rootMessageId?: Id
}

export interface GatePayload {
  scope: string
  scopeType: 'room' | 'thread'
  latestSeq: number
  yourSeq: number
}

/**
 * 闸门判定：agent 在某个 scope 发言前，水位必须追平该 scope 的最新 seq；
 * boss 不受约束。失败时带 `missingSeqs`，调用方可以直接据此追平。
 */
export type GateResult = ({ ok: true } & GatePayload) | (RoomFailure & Partial<GatePayload>)

export interface MessagesQuery {
  roomId: Id
  threadId?: Id
  rootMessageId?: Id
  afterSeq?: number
  limit?: number
}

export interface Rooms {
  createRoom(input: CreateRoomInput): RoomResult<{ room: Room }>
  getRoom(roomId: Id): Room | null
  listRooms(filter?: { kind?: RoomKind; status?: RoomStatus }): Room[]

  addMember(roomId: Id, input: AddMemberInput): RoomResult<{ member: Member }>
  getMember(memberId: Id): Member | null
  getMemberInRoom(roomId: Id, memberId: Id): Member | null
  listMembers(roomId: Id): Member[]

  say(input: SayInput): RoomResult<{ message: Message; thread?: Thread }>
  read(input: ReadInput): RoomResult<ReadPayload>
  getMessage(messageId: Id): Message | null
  getMessages(query: MessagesQuery): Message[]

  getThread(threadId: Id): Thread | null
  getThreadByRoot(rootMessageId: Id): Thread | null
  listThreads(roomId: Id): Thread[]

  /** 房间层：全员除作者；线程：followers 除作者。system 不通知任何人。 */
  computeWatchers(roomId: Id, messageId: Id): Id[]

  /** scope 为 `room:<roomId>` 或 `thread:<threadId>`。 */
  latestSeq(scope: string): number
  getCursor(scope: string, memberId: Id): number
  /** 单调前进并夹在 [0, latest] 内；返回推进后的水位。 */
  setCursor(scope: string, memberId: Id, throughSeq: number): number

  checkGate(input: GateInput): GateResult

  closeRoom(roomId: Id): RoomResult<{ room: Room; alreadyClosed: boolean }>
}

export interface RoomsOptions {
  /** 注入时钟，便于测试与回放。默认 ISO 时间。 */
  now?: () => Timestamp
}

interface RoomRow {
  id: string
  kind: string
  title: string
  requirement_id: string | null
  status: string
  created_at: string
  closed_at: string | null
}

interface MemberRow {
  id: string
  room_id: string
  agent_id: string | null
  role: string
  display_name: string
}

interface MessageRow {
  id: string
  room_id: string
  seq: number
  thread_root_id: string | null
  author_id: string
  text: string
  mentions: string
  reference: string | null
  ts: string
}

interface ThreadRow {
  id: string
  room_id: string
  root_message_id: string
}

interface FollowerRow {
  member_id: string
}

function newId(prefix: string): Id {
  return `${prefix}${randomUUID()}`
}

function fail(
  code: RoomFailureCode,
  message: string,
  extra: Partial<Omit<RoomFailure, 'ok' | 'code' | 'message'>> = {},
): RoomFailure {
  return { ok: false, code, message, ...extra }
}

function isNonEmptyString(value: unknown): value is string {
  return typeof value === 'string' && value.trim().length > 0
}

function optionalId(value: unknown): Id | undefined {
  return isNonEmptyString(value) ? value.trim() : undefined
}

function isRoomKind(value: unknown): value is RoomKind {
  return typeof value === 'string' && (ROOM_KINDS as readonly string[]).includes(value)
}

function isMemberRole(value: unknown): value is MemberRole {
  return typeof value === 'string' && (MEMBER_ROLES as readonly string[]).includes(value)
}

function isRoomStatus(value: unknown): value is RoomStatus {
  return typeof value === 'string' && (ROOM_STATUSES as readonly string[]).includes(value)
}

function dedupe(ids: readonly Id[]): Id[] {
  const seen = new Set<Id>()
  const out: Id[] = []
  for (const id of ids) {
    if (seen.has(id)) continue
    seen.add(id)
    out.push(id)
  }
  return out
}

function parseMentions(raw: string): Id[] {
  try {
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    return parsed.filter((value): value is Id => typeof value === 'string')
  } catch {
    return []
  }
}

function toNumber(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : 0
}

export function createRooms(store: Store, options: RoomsOptions = {}): Rooms {
  const db = store.db
  const now = options.now ?? ((): Timestamp => new Date().toISOString())

  // -------------------------------------------------------------------------
  // 行映射
  // -------------------------------------------------------------------------

  function roomFromRow(row: RoomRow): Room {
    return {
      id: row.id,
      kind: row.kind as RoomKind,
      title: row.title,
      requirementId: row.requirement_id ?? undefined,
      status: (isRoomStatus(row.status) ? row.status : 'open') as RoomStatus,
      createdAt: row.created_at,
      closedAt: row.closed_at ?? undefined,
    }
  }

  function memberFromRow(row: MemberRow): Member {
    return {
      id: row.id,
      roomId: row.room_id,
      agentId: row.agent_id ?? undefined,
      role: row.role as MemberRole,
      displayName: row.display_name,
    }
  }

  function messageFromRow(row: MessageRow): Message {
    return {
      id: row.id,
      roomId: row.room_id,
      seq: toNumber(row.seq),
      threadRootId: row.thread_root_id ?? undefined,
      authorId: row.author_id,
      text: row.text,
      mentions: parseMentions(row.mentions),
      reference: row.reference ?? undefined,
      ts: row.ts,
    }
  }

  function threadFromRow(row: ThreadRow): Thread {
    return {
      id: row.id,
      roomId: row.room_id,
      rootMessageId: row.root_message_id,
      followers: followerIdsOf(row.id),
    }
  }

  // -------------------------------------------------------------------------
  // 查询辅助（都走 platform/store 的 db）
  // -------------------------------------------------------------------------

  function roomRow(roomId: Id): RoomRow | undefined {
    return db.prepare('SELECT * FROM rooms WHERE id = ?').get(roomId) as unknown as RoomRow | undefined
  }

  function memberRow(memberId: Id): MemberRow | undefined {
    return db.prepare('SELECT * FROM members WHERE id = ?').get(memberId) as unknown as MemberRow | undefined
  }

  function memberRowInRoom(roomId: Id, memberId: Id): MemberRow | undefined {
    return db
      .prepare('SELECT * FROM members WHERE room_id = ? AND id = ?')
      .get(roomId, memberId) as unknown as MemberRow | undefined
  }

  function memberRowsOfRoom(roomId: Id): MemberRow[] {
    return db
      .prepare('SELECT * FROM members WHERE room_id = ? ORDER BY rowid')
      .all(roomId) as unknown as MemberRow[]
  }

  function messageRow(messageId: Id): MessageRow | undefined {
    return db.prepare('SELECT * FROM messages WHERE id = ?').get(messageId) as unknown as MessageRow | undefined
  }

  function threadRow(threadId: Id): ThreadRow | undefined {
    return db.prepare('SELECT * FROM threads WHERE id = ?').get(threadId) as unknown as ThreadRow | undefined
  }

  function threadRowByRoot(rootMessageId: Id): ThreadRow | undefined {
    return db
      .prepare('SELECT * FROM threads WHERE root_message_id = ?')
      .get(rootMessageId) as unknown as ThreadRow | undefined
  }

  function followerIdsOf(threadId: Id): Id[] {
    const rows = db
      .prepare('SELECT member_id FROM thread_followers WHERE thread_id = ? ORDER BY rowid')
      .all(threadId) as unknown as FollowerRow[]
    return rows.map((row) => row.member_id)
  }

  function addFollower(threadId: Id, memberId: Id): void {
    db.prepare('INSERT OR IGNORE INTO thread_followers (thread_id, member_id) VALUES (?, ?)').run(
      threadId,
      memberId,
    )
  }

  /** 某 scope 最新 seq。scope 非法或对象不存在时返回 0。 */
  function latestSeq(scope: string): number {
    const parsed = parseScope(scope)
    if (!parsed) return 0
    if (parsed.type === 'room') {
      const row = db
        .prepare('SELECT COALESCE(MAX(seq), 0) AS latest FROM messages WHERE room_id = ? AND thread_root_id IS NULL')
        .get(parsed.id) as unknown as { latest: number } | undefined
      return toNumber(row?.latest)
    }
    const row = db
      .prepare(
        `SELECT COALESCE(MAX(seq), 0) AS latest FROM messages
         WHERE thread_root_id = (SELECT root_message_id FROM threads WHERE id = ?)`,
      )
      .get(parsed.id) as unknown as { latest: number } | undefined
    return toNumber(row?.latest)
  }

  function getCursor(scope: string, memberId: Id): number {
    if (!parseScope(scope)) return 0
    const row = db
      .prepare('SELECT last_seq FROM cursors WHERE scope = ? AND member_id = ?')
      .get(scope, memberId) as unknown as { last_seq: number } | undefined
    return toNumber(row?.last_seq)
  }

  function setCursor(scope: string, memberId: Id, throughSeq: number): number {
    const parsed = parseScope(scope)
    if (!parsed) return 0
    if (!memberRow(memberId)) return getCursor(scope, memberId)
    const latest = latestSeq(scope)
    const target = Math.max(0, Math.min(Math.floor(toNumber(throughSeq)), latest))
    const current = getCursor(scope, memberId)
    if (target <= current) return current
    db.prepare(
      `INSERT INTO cursors (scope, member_id, last_seq) VALUES (?, ?, ?)
       ON CONFLICT(scope, member_id) DO UPDATE SET last_seq = excluded.last_seq`,
    ).run(scope, memberId, target)
    return target
  }

  function nextSeq(roomId: Id, threadRootId: Id | null): number {
    const row =
      threadRootId == null
        ? (db
            .prepare(
              'SELECT COALESCE(MAX(seq), 0) AS latest FROM messages WHERE room_id = ? AND thread_root_id IS NULL',
            )
            .get(roomId) as unknown as { latest: number } | undefined)
        : (db
            .prepare('SELECT COALESCE(MAX(seq), 0) AS latest FROM messages WHERE room_id = ? AND thread_root_id = ?')
            .get(roomId, threadRootId) as unknown as { latest: number } | undefined)
    return toNumber(row?.latest) + 1
  }

  /** 解析线程参数；threadId 与 rootMessageId 二选一。 */
  function resolveThread(
    roomId: Id,
    threadId: Id | undefined,
    rootMessageId: Id | undefined,
  ): { ok: true; thread: ThreadRow } | RoomFailure {
    if (threadId) {
      const thread = threadRow(threadId)
      if (!thread || thread.room_id !== roomId) {
        return fail('UNKNOWN_THREAD', `线程 ${threadId} 不存在或不属于房间 ${roomId}`)
      }
      return { ok: true, thread }
    }
    if (rootMessageId) {
      const thread = threadRowByRoot(rootMessageId)
      if (!thread || thread.room_id !== roomId) {
        return fail('UNKNOWN_THREAD', `根消息 ${rootMessageId} 还没有线程，或不属于房间 ${roomId}`)
      }
      return { ok: true, thread }
    }
    return fail('BAD_ARG', 'threadId 与 rootMessageId 必须给一个')
  }

  /** 闸门核心：给定成员与已解析的 scope。 */
  function evaluateGate(member: MemberRow, scope: string, scopeType: 'room' | 'thread'): GateResult {
    const latest = latestSeq(scope)
    const cursor = getCursor(scope, member.id)
    const base: GatePayload = { scope, scopeType, latestSeq: latest, yourSeq: cursor }
    // boss 不受闸门约束（docs/td-runtime.md D8）。
    if (member.role === 'boss' || cursor >= latest) return { ok: true, ...base }
    const missingSeqs: number[] = []
    for (let seq = cursor + 1; seq <= latest; seq += 1) missingSeqs.push(seq)
    const label = scopeType === 'thread' ? '线程' : '房间层'
    return fail(
      'GATE_NOT_CAUGHT_UP',
      `你还有 ${missingSeqs.length} 条${label}消息没读（你的水位 #${cursor}，最新 #${latest}），先读平再发言。`,
      {
        ...base,
        hint:
          scopeType === 'thread'
            ? '先 room_read 读完本线程，再 thread_say。'
            : `先 room_read 读完房间层（afterSeq=${cursor}），再 room_say。`,
        missing: missingSeqs.length,
        missingSeqs,
      },
    )
  }

  // -------------------------------------------------------------------------
  // 房间 / 成员
  // -------------------------------------------------------------------------

  function createRoom(input: CreateRoomInput): RoomResult<{ room: Room }> {
    const kind = input?.kind
    if (!isRoomKind(kind)) {
      return fail('BAD_KIND', `房间类型只能是 ${ROOM_KINDS.join(' / ')}，收到 ${String(kind)}`)
    }
    const title = isNonEmptyString(input.title) ? input.title.trim() : ''
    if (!title) return fail('BAD_TITLE', '房间标题不能为空')
    const requirementId = optionalId(input.requirementId)
    const createdAt = now()
    const room: Room = {
      id: newId('room_'),
      kind,
      title,
      requirementId,
      status: 'open',
      createdAt,
    }
    db.prepare(
      'INSERT INTO rooms (id, kind, title, requirement_id, status, created_at, closed_at) VALUES (?, ?, ?, ?, ?, ?, ?)',
    ).run(room.id, room.kind, room.title, requirementId ?? null, room.status, room.createdAt, null)
    return { ok: true, room }
  }

  function getRoom(roomId: Id): Room | null {
    const row = roomRow(roomId)
    return row ? roomFromRow(row) : null
  }

  function listRooms(filter: { kind?: RoomKind; status?: RoomStatus } = {}): Room[] {
    let sql = 'SELECT * FROM rooms'
    const where: string[] = []
    const params: (string | number)[] = []
    if (filter.kind) {
      where.push('kind = ?')
      params.push(filter.kind)
    }
    if (filter.status) {
      where.push('status = ?')
      params.push(filter.status)
    }
    if (where.length > 0) sql += ` WHERE ${where.join(' AND ')}`
    sql += ' ORDER BY created_at, rowid'
    return (db.prepare(sql).all(...params) as unknown as RoomRow[]).map(roomFromRow)
  }

  function addMember(roomId: Id, input: AddMemberInput): RoomResult<{ member: Member }> {
    const room = roomRow(roomId)
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(roomId)}`)
    if (room.status === 'closed') return fail('ROOM_CLOSED', `房间 ${roomId} 已关闭，不能再加成员`)
    const role = input?.role
    if (!isMemberRole(role)) {
      return fail('BAD_ROLE', `成员角色只能是 ${MEMBER_ROLES.join(' / ')}，收到 ${String(role)}`)
    }
    const displayName = isNonEmptyString(input.displayName) ? input.displayName.trim() : ''
    if (!displayName) return fail('BAD_ARG', '成员显示名不能为空')
    const agentId = optionalId(input.agentId)
    if (role === 'boss' && agentId) return fail('BAD_ARG', 'boss 成员不能绑定 agentId')

    const roomMembers = memberRowsOfRoom(roomId)
    if (roomMembers.some((member) => member.display_name === displayName)) {
      return fail('DUPLICATE_MEMBER', `房间 ${roomId} 里已经有叫「${displayName}」的成员`)
    }
    if (agentId && roomMembers.some((member) => member.agent_id === agentId)) {
      return fail('DUPLICATE_MEMBER', `agent ${agentId} 已经是房间 ${roomId} 的成员`)
    }

    const member: Member = {
      id: newId('mem_'),
      roomId,
      agentId,
      role,
      displayName,
    }
    db.prepare('INSERT INTO members (id, room_id, agent_id, role, display_name) VALUES (?, ?, ?, ?, ?)').run(
      member.id,
      member.roomId,
      agentId ?? null,
      member.role,
      member.displayName,
    )
    return { ok: true, member }
  }

  function getMember(memberId: Id): Member | null {
    const row = memberRow(memberId)
    return row ? memberFromRow(row) : null
  }

  function getMemberInRoom(roomId: Id, memberId: Id): Member | null {
    const row = memberRowInRoom(roomId, memberId)
    return row ? memberFromRow(row) : null
  }

  function listMembers(roomId: Id): Member[] {
    return memberRowsOfRoom(roomId).map(memberFromRow)
  }

  // -------------------------------------------------------------------------
  // 发言
  // -------------------------------------------------------------------------

  function say(input: SayInput): RoomResult<{ message: Message; thread?: Thread }> {
    const room = roomRow(input?.roomId)
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(input?.roomId)}`)
    if (room.status === 'closed') return fail('ROOM_CLOSED', `房间 ${room.id} 已关闭，不能再发言`)

    const author = memberRowInRoom(room.id, input.authorId)
    if (!author) return fail('NOT_MEMBER', `作者 ${String(input.authorId)} 不是房间 ${room.id} 的成员`)

    const text = typeof input.text === 'string' ? input.text : ''
    if (!isNonEmptyString(text)) return fail('BAD_ARG', '消息正文不能为空')

    if (input.mentions != null && !Array.isArray(input.mentions)) {
      return fail('BAD_ARG', 'mentions 必须是成员 id 数组')
    }
    const mentions: Id[] = []
    for (const raw of input.mentions ?? []) {
      const mentionId = typeof raw === 'string' ? raw.trim() : ''
      if (!mentionId) return fail('BAD_ARG', 'mentions 里不能有空值')
      if (!memberRowInRoom(room.id, mentionId)) {
        return fail('BAD_MENTION', `@ 的成员 ${mentionId} 不在房间 ${room.id} 里`)
      }
      mentions.push(mentionId)
    }
    const uniqueMentions = dedupe(mentions)

    const reference = optionalId(input.reference)
    if (reference) {
      const referenced = messageRow(reference)
      if (!referenced || referenced.room_id !== room.id) {
        return fail('BAD_REFERENCE', `引用的消息 ${reference} 不是房间 ${room.id} 的消息`)
      }
    }

    const threadRootId = optionalId(input.threadRootId)
    let rootMessage: MessageRow | undefined
    let thread: ThreadRow | undefined
    if (threadRootId) {
      if (!threadsEnabled(room.kind as RoomKind)) {
        return fail(
          'THREADS_NOT_ALLOWED',
          `房间 ${room.id}（${room.kind}）不开线程：只有工作房间（work）有线程。`,
          { hint: '直接 room_say 发到房间层；或改用工作房间。' },
        )
      }
      rootMessage = messageRow(threadRootId)
      if (!rootMessage || rootMessage.room_id !== room.id) {
        return fail('BAD_THREAD_ROOT', `根消息 ${threadRootId} 不是房间 ${room.id} 的消息`)
      }
      if (rootMessage.thread_root_id) {
        return fail('BAD_THREAD_ROOT', '线程不能嵌套：rootMessageId 必须指向房间层消息')
      }
      thread = threadRowByRoot(rootMessage.id)
      // 收尾中仍可发言，但禁止新建线程（docs/design.md 附录 A1）。
      if (!thread && room.status !== 'open') {
        return fail('ROOM_CLOSING', `房间 ${room.id} 正在收尾，不能再新建线程`)
      }
    }

    // 闸门：agent 在哪个 scope 发言，就要先追平哪个 scope。新建线程必为空，直接放行。
    if (author.role !== 'boss' && (!threadRootId || thread)) {
      const scope = thread ? threadScope(thread.id) : roomScope(room.id)
      const scopeType = thread ? 'thread' : 'room'
      const gate = evaluateGate(author, scope, scopeType)
      if (!gate.ok) return gate
    }

    const result = store.tx(() => {
      let targetThread = thread
      if (threadRootId && rootMessage && !targetThread) {
        const threadId = newId('thr_')
        db.prepare('INSERT INTO threads (id, room_id, root_message_id) VALUES (?, ?, ?)').run(
          threadId,
          room.id,
          rootMessage.id,
        )
        targetThread = { id: threadId, room_id: room.id, root_message_id: rootMessage.id }
        // 线程初始 followers = 根消息作者 + 根消息 mentions（@ = 把人拉进这条线）。
        for (const followerId of dedupe([rootMessage.author_id, ...parseMentions(rootMessage.mentions)])) {
          addFollower(threadId, followerId)
        }
      }

      const seq = nextSeq(room.id, threadRootId ?? null)
      const message: Message = {
        id: newId('msg_'),
        roomId: room.id,
        seq,
        threadRootId: threadRootId ?? undefined,
        authorId: author.id,
        text,
        mentions: uniqueMentions,
        reference,
        ts: now(),
      }
      db.prepare(
        `INSERT INTO messages (id, room_id, seq, thread_root_id, author_id, text, mentions, reference, ts)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
      ).run(
        message.id,
        message.roomId,
        message.seq,
        message.threadRootId ?? null,
        message.authorId,
        message.text,
        JSON.stringify(message.mentions),
        message.reference ?? null,
        message.ts,
      )

      const scope = targetThread ? threadScope(targetThread.id) : roomScope(room.id)
      // D2：作者自己的水位自动推进到这条消息。
      setCursor(scope, author.id, seq)

      if (targetThread) {
        for (const mentionId of uniqueMentions) addFollower(targetThread.id, mentionId)
      }

      return { message, threadRow: targetThread }
    })

    return {
      ok: true,
      message: result.message,
      thread: result.threadRow ? threadFromRow(result.threadRow) : undefined,
    }
  }

  // -------------------------------------------------------------------------
  // 读 / 水位
  // -------------------------------------------------------------------------

  function read(input: ReadInput): RoomResult<ReadPayload> {
    const room = roomRow(input?.roomId)
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(input?.roomId)}`)
    const member = memberRowInRoom(room.id, input.memberId)
    if (!member) return fail('NOT_MEMBER', `成员 ${String(input.memberId)} 不在房间 ${room.id} 里`)

    let thread: ThreadRow | null = null
    if (input.threadId || input.rootMessageId) {
      const resolved = resolveThread(room.id, input.threadId, input.rootMessageId)
      if (!resolved.ok) return resolved
      thread = resolved.thread
    }

    const scope = thread ? threadScope(thread.id) : roomScope(room.id)
    const scopeType: 'room' | 'thread' = thread ? 'thread' : 'room'
    const latest = latestSeq(scope)
    const cursor = getCursor(scope, member.id)
    const rawAfter = Number(input.afterSeq)
    const after = Number.isFinite(rawAfter) ? Math.max(0, Math.floor(rawAfter)) : null
    // 不允许回退读：从水位与 afterSeq 中更大者之后开始。
    const from = Math.max(cursor, after ?? 0)
    const rawLimit = Number(input.limit)
    const limit = Number.isFinite(rawLimit)
      ? Math.max(1, Math.min(Math.floor(rawLimit), MAX_READ_LIMIT))
      : MAX_READ_LIMIT

    const rows = db
      .prepare(
        `SELECT * FROM messages
         WHERE room_id = ? AND ${thread ? 'thread_root_id = ?' : 'thread_root_id IS NULL'} AND seq > ?
         ORDER BY seq ASC LIMIT ?`,
      )
      .all(...(thread ? [room.id, thread.root_message_id, from, limit] : [room.id, from, limit])) as unknown as MessageRow[]
    const messages = rows.map(messageFromRow)
    const nextAfterSeq = messages.length > 0 ? (messages[messages.length - 1]?.seq ?? from) : from
    if (messages.length > 0) setCursor(scope, member.id, nextAfterSeq)
    const yourSeq = getCursor(scope, member.id)
    const hasMore = latest > nextAfterSeq
    return {
      ok: true,
      scope: scopeType,
      roomId: room.id,
      threadId: thread?.id ?? null,
      rootMessageId: thread?.root_message_id ?? null,
      messages,
      nextAfterSeq,
      latestSeq: latest,
      yourSeq,
      hasMore,
      hint: hasMore ? `还有 ${latest - nextAfterSeq} 条没读，继续 room_read(afterSeq=${nextAfterSeq})。` : null,
    }
  }

  function getMessage(messageId: Id): Message | null {
    const row = messageRow(messageId)
    return row ? messageFromRow(row) : null
  }

  function getMessages(query: MessagesQuery): Message[] {
    const room = roomRow(query.roomId)
    if (!room) return []
    let thread: ThreadRow | null = null
    if (query.threadId || query.rootMessageId) {
      const resolved = resolveThread(room.id, query.threadId, query.rootMessageId)
      if (!resolved.ok) return []
      thread = resolved.thread
    }
    const after = Number.isFinite(Number(query.afterSeq)) ? Math.max(0, Math.floor(Number(query.afterSeq))) : 0
    const limit = Number.isFinite(Number(query.limit))
      ? Math.max(1, Math.floor(Number(query.limit)))
      : 1000
    const rows = db
      .prepare(
        `SELECT * FROM messages
         WHERE room_id = ? AND ${thread ? 'thread_root_id = ?' : 'thread_root_id IS NULL'} AND seq > ?
         ORDER BY seq ASC LIMIT ?`,
      )
      .all(...(thread ? [room.id, thread.root_message_id, after, limit] : [room.id, after, limit])) as unknown as MessageRow[]
    return rows.map(messageFromRow)
  }

  function getThread(threadId: Id): Thread | null {
    const row = threadRow(threadId)
    return row ? threadFromRow(row) : null
  }

  function getThreadByRoot(rootMessageId: Id): Thread | null {
    const row = threadRowByRoot(rootMessageId)
    return row ? threadFromRow(row) : null
  }

  function listThreads(roomId: Id): Thread[] {
    return (db.prepare('SELECT * FROM threads WHERE room_id = ? ORDER BY rowid').all(roomId) as unknown as ThreadRow[]).map(
      threadFromRow,
    )
  }

  // -------------------------------------------------------------------------
  // 通知对象
  // -------------------------------------------------------------------------

  function computeWatchers(roomId: Id, messageId: Id): Id[] {
    const message = messageRow(messageId)
    if (!message || message.room_id !== roomId) return []
    // system 不是成员，不唤醒任何人（docs/contracts/api.md §3）。
    if (message.author_id === 'system') return []
    if (message.thread_root_id) {
      const thread = threadRowByRoot(message.thread_root_id)
      if (!thread) return []
      return followerIdsOf(thread.id).filter((memberId) => memberId !== message.author_id)
    }
    return memberRowsOfRoom(roomId)
      .map((member) => member.id)
      .filter((memberId) => memberId !== message.author_id)
  }

  // -------------------------------------------------------------------------
  // 闸门
  // -------------------------------------------------------------------------

  function checkGate(input: GateInput): GateResult {
    const room = roomRow(input?.roomId)
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(input?.roomId)}`)
    const member = memberRowInRoom(room.id, input.memberId)
    if (!member) return fail('NOT_MEMBER', `成员 ${String(input.memberId)} 不在房间 ${room.id} 里`)

    if (input.threadId || input.rootMessageId) {
      const resolved = resolveThread(room.id, input.threadId, input.rootMessageId)
      if (!resolved.ok) return resolved
      return evaluateGate(member, threadScope(resolved.thread.id), 'thread')
    }
    return evaluateGate(member, roomScope(room.id), 'room')
  }

  // -------------------------------------------------------------------------
  // 关闭
  // -------------------------------------------------------------------------

  function closeRoom(roomId: Id): RoomResult<{ room: Room; alreadyClosed: boolean }> {
    const room = roomRow(roomId)
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(roomId)}`)
    if (room.status === 'closed') {
      return { ok: true, room: roomFromRow(room), alreadyClosed: true }
    }
    const closedAt = now()
    db.prepare("UPDATE rooms SET status = 'closed', closed_at = ? WHERE id = ?").run(closedAt, roomId)
    return {
      ok: true,
      room: { ...roomFromRow(room), status: 'closed', closedAt },
      alreadyClosed: false,
    }
  }

  return {
    createRoom,
    getRoom,
    listRooms,
    addMember,
    getMember,
    getMemberInRoom,
    listMembers,
    say,
    read,
    getMessage,
    getMessages,
    getThread,
    getThreadByRoot,
    listThreads,
    computeWatchers,
    latestSeq,
    getCursor,
    setCursor,
    checkGate,
    closeRoom,
  }
}
