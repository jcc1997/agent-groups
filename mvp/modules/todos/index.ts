// 模块：todos。boss 待办三类（会议 / 审批 / 验收）的状态机。
//
// 规则来源：docs/mvp.md §5.3、M5/M6、附录 A；docs/design.md 附录 C/E。
//
// 边界：
//   - 只碰 todos / meetings / approvals / acceptances 四张表；
//   - 房间通过注入的 Rooms 接口创建、加人、关闭，绝不直接读写 rooms / members 表；
//   - 所有写操作走 store.tx，房间与待办的创建要么一起成功，要么一起回滚。
//
// 核心不变量：每个 leader 同时只能有一条 pending 待办。它在有未完成待办时再发起
// 会议 / 审批 / 验收，平台直接拒绝（不做排队），抛 LEADER_HAS_PENDING。
//
// 知会不在待办里：leader 直接在和boss的直聊房间里说话（私聊）。
//
// 完成判定由真实状态推进：
//   会议   → 房间关闭（closeMeeting）
//   审批   → 作出 approved / rejected 决定（decideApproval）
//   验收   → 作出 accepted / rejected 决定（decideAcceptance）
//
// 待办列表排序：pending 按 会议 → 审批 → 验收，同类别按时间；
// done 按完成时间倒序（docs/mvp.md §5.3）。

import { randomUUID } from 'node:crypto'
import type {
  Acceptance,
  Approval,
  Id,
  Meeting,
  MemberRole,
  Room,
  Todo,
  TodoKind,
  TodoStatus,
  Timestamp,
} from '../../platform/contracts.ts'
import type { Store } from '../../platform/store.ts'
import type { RoomResult, Rooms } from '../rooms/index.ts'

export const MODULE_NAME = 'todos'

/** 展示顺序：会议 → 审批 → 验收。 */
export const TODO_KINDS: readonly TodoKind[] = ['meeting', 'approval', 'acceptance']

const KIND_RANK: Record<TodoKind, number> = {
  meeting: 0,
  approval: 1,
  acceptance: 2,
}

// ---------------------------------------------------------------------------
// 错误：结构化错误（code / message / hint / retryable），工具层可直接转成 MCP 错误体。
// ---------------------------------------------------------------------------

export type TodoErrorCode =
  | 'VALIDATION_ERROR'
  | 'LEADER_HAS_PENDING'
  | 'TODO_NOT_FOUND'
  | 'MEETING_NOT_FOUND'
  | 'APPROVAL_NOT_FOUND'
  | 'APPROVAL_ALREADY_DECIDED'
  | 'ACCEPTANCE_NOT_FOUND'
  | 'ACCEPTANCE_ALREADY_DECIDED'
  | 'ROOM_ERROR'

export interface TodoErrorPayload {
  ok: false
  error: {
    code: TodoErrorCode
    message: string
    hint: string
    retryable: boolean
  }
}

export interface TodoErrorOptions {
  hint?: string
  retryable?: boolean
}

export class TodoError extends Error {
  readonly code: TodoErrorCode
  readonly hint: string
  readonly retryable: boolean

  constructor(code: TodoErrorCode, message: string, options: TodoErrorOptions = {}) {
    super(message)
    this.name = 'TodoError'
    this.code = code
    this.hint = options.hint ?? ''
    this.retryable = options.retryable ?? false
  }

  toPayload(): TodoErrorPayload {
    return {
      ok: false,
      error: {
        code: this.code,
        message: this.message,
        hint: this.hint,
        retryable: this.retryable,
      },
    }
  }
}

export function isTodoError(error: unknown): error is TodoError {
  return error instanceof TodoError
}

// ---------------------------------------------------------------------------
// 入参与返回值
// ---------------------------------------------------------------------------

export interface TodoMemberInput {
  role: MemberRole
  displayName: string
  agentId?: Id
}

export interface TodoFilter {
  leaderId?: Id
  kind?: TodoKind
  status?: TodoStatus
}

export interface RequestMeetingInput {
  leaderId: Id
  title: string
  /** 会议归属的需求（可选）。 */
  requirementId?: Id
  members: TodoMemberInput[]
}

export interface RequestApprovalInput {
  requesterAgentId: Id
  deciderAgentId?: Id
  leaderId: Id
  kind: string
  payload?: unknown
}

export interface SubmitAcceptanceInput {
  requirementId: Id
  leaderId: Id
  summary: string
  branch: string
  evidence?: string
  members: TodoMemberInput[]
}

export interface MeetingFilter {
  status?: Meeting['status']
}

export interface AcceptanceFilter {
  requirementId?: Id
  status?: string
}

export interface Todos {
  get(todoId: Id): Todo | null
  list(filter?: TodoFilter): Todo[]
  pendingForLeader(leaderId: Id): Todo | null
  /** 幂等：已完成直接返回原记录，不刷新 resolvedAt。 */
  resolve(todoId: Id): Todo

  // 会议
  requestMeeting(input: RequestMeetingInput): { meeting: Meeting; room: Room; todo: Todo }
  closeMeeting(meetingId: Id): { meeting: Meeting; room: Room; todo: Todo }
  getMeeting(id: Id): Meeting | null
  listMeetings(filter?: MeetingFilter): Meeting[]

  // 审批
  requestApproval(input: RequestApprovalInput): { approval: Approval; todo: Todo }
  decideApproval(
    approvalId: Id,
    decision: 'approved' | 'rejected',
    deciderAgentId?: Id,
  ): { approval: Approval; todo: Todo }
  getApproval(id: Id): Approval | null

  // 验收
  submitAcceptance(input: SubmitAcceptanceInput): { acceptance: Acceptance; room: Room; todo: Todo }
  decideAcceptance(
    acceptanceId: Id,
    decision: 'accepted' | 'rejected',
    bossMemberId?: Id,
  ): { acceptance: Acceptance; todo: Todo }
  getAcceptance(id: Id): Acceptance | null
  listAcceptances(filter?: AcceptanceFilter): Acceptance[]

}

export interface TodosDeps {
  rooms: Rooms
  /** 注入时钟，便于测试与回放。默认 ISO 时间。 */
  now?: () => Timestamp
}

// ---------------------------------------------------------------------------
// 行类型（snake_case，直接对应 platform/store 的迁移）
// ---------------------------------------------------------------------------

interface TodoRow {
  id: string
  kind: string
  leader_id: string
  title: string
  status: string
  ref_id: string | null
  context: string | null
  created_at: string
  resolved_at: string | null
}

interface MeetingRow {
  id: string
  room_id: string
  leader_id: string
  title: string
  status: string
  requirement_id: string | null
  created_at: string
  closed_at: string | null
}

interface ApprovalRow {
  id: string
  requester_agent_id: string
  decider_agent_id: string | null
  kind: string
  payload: string
  status: string
  created_at: string
  resolved_at: string | null
}

interface AcceptanceRow {
  id: string
  requirement_id: string
  leader_id: string
  room_id: string | null
  summary: string
  branch: string
  evidence: string
  status: string
  created_at: string
  resolved_at: string | null
}

// ---------------------------------------------------------------------------
// 纯函数辅助
// ---------------------------------------------------------------------------

function newId(prefix: string): Id {
  return `${prefix}_${randomUUID()}`
}

function isNonEmptyString(value: unknown): value is string {
  return typeof value === 'string' && value.trim().length > 0
}

function requireId(value: unknown, field: string): Id {
  if (!isNonEmptyString(value)) {
    throw new TodoError('VALIDATION_ERROR', `${field} 必须是非空字符串`, {
      hint: `请传入合法的 ${field}`,
    })
  }
  return value.trim()
}

function requireText(value: unknown, field: string): string {
  if (!isNonEmptyString(value)) {
    throw new TodoError('VALIDATION_ERROR', `${field} 不能为空`, {
      hint: `请传入非空的 ${field}`,
    })
  }
  return value.trim()
}

function optionalId(value: unknown): Id | undefined {
  return isNonEmptyString(value) ? value.trim() : undefined
}

function isMemberRole(value: unknown): value is MemberRole {
  return value === 'boss' || value === 'leader' || value === 'niuma'
}

/** 运行时校验成员列表；类型签名之外再多挡一层，避免坏数据穿透到 rooms。 */
function requireMembers(value: unknown): TodoMemberInput[] {
  if (!Array.isArray(value)) {
    throw new TodoError('VALIDATION_ERROR', 'members 必须是成员数组', {
      hint: '形如 [{ role: "boss", displayName: "boss" }]',
    })
  }
  return value.map((raw, index) => {
    if (raw === null || typeof raw !== 'object') {
      throw new TodoError('VALIDATION_ERROR', `members[${index}] 必须是对象`)
    }
    const member = raw as { role?: unknown; displayName?: unknown; agentId?: unknown }
    if (!isMemberRole(member.role)) {
      throw new TodoError('VALIDATION_ERROR', `members[${index}].role 只能是 boss / leader / niuma`)
    }
    const displayName = requireText(member.displayName, `members[${index}].displayName`)
    return { role: member.role, displayName, agentId: optionalId(member.agentId) }
  })
}

/** approval.payload 落库为 TEXT：对象序列化，字符串原样保存，空值落 '{}'。 */
function encodePayload(payload: unknown): string {
  if (payload === undefined || payload === null) return '{}'
  if (typeof payload === 'string') return payload
  return JSON.stringify(payload) ?? '{}'
}

function todoFromRow(row: TodoRow): Todo {
  return {
    id: row.id,
    kind: row.kind as TodoKind,
    leaderId: row.leader_id,
    title: row.title,
    status: row.status === 'done' ? 'done' : 'pending',
    refId: row.ref_id ?? undefined,
    context: row.context ?? undefined,
    createdAt: row.created_at,
    resolvedAt: row.resolved_at ?? undefined,
  }
}

function meetingFromRow(row: MeetingRow): Meeting {
  return {
    id: row.id,
    roomId: row.room_id,
    leaderId: row.leader_id,
    ...(row.requirement_id !== null ? { requirementId: row.requirement_id } : {}),
    title: row.title,
    status: row.status === 'closed' ? 'closed' : 'open',
    createdAt: row.created_at,
    closedAt: row.closed_at ?? undefined,
  }
}

function approvalFromRow(row: ApprovalRow): Approval {
  const status = row.status === 'approved' || row.status === 'rejected' ? row.status : 'pending'
  return {
    id: row.id,
    requesterAgentId: row.requester_agent_id,
    deciderAgentId: row.decider_agent_id ?? undefined,
    kind: row.kind,
    payload: row.payload,
    status,
    createdAt: row.created_at,
    resolvedAt: row.resolved_at ?? undefined,
  }
}

function acceptanceFromRow(row: AcceptanceRow): Acceptance {
  const status =
    row.status === 'accepted' || row.status === 'rejected' ? row.status : 'submitted'
  return {
    id: row.id,
    requirementId: row.requirement_id,
    leaderId: row.leader_id,
    roomId: row.room_id ?? undefined,
    summary: row.summary,
    branch: row.branch,
    evidence: row.evidence,
    status,
    createdAt: row.created_at,
    resolvedAt: row.resolved_at ?? undefined,
  }
}

function sortPending(todos: Todo[]): Todo[] {
  return [...todos].sort((left, right) => {
    const byKind = KIND_RANK[left.kind] - KIND_RANK[right.kind]
    if (byKind !== 0) return byKind
    return left.createdAt.localeCompare(right.createdAt)
  })
}

function sortDone(todos: Todo[]): Todo[] {
  return [...todos].sort((left, right) => {
    const leftAt = left.resolvedAt ?? left.createdAt
    const rightAt = right.resolvedAt ?? right.createdAt
    return rightAt.localeCompare(leftAt)
  })
}

// ---------------------------------------------------------------------------
// 主体
// ---------------------------------------------------------------------------

export function createTodos(store: Store, deps: TodosDeps): Todos {
  if (!deps || !deps.rooms) {
    throw new Error('[todos] createTodos 需要注入 rooms 依赖')
  }
  const rooms = deps.rooms
  const now = deps.now ?? ((): Timestamp => new Date().toISOString())

  // -------------------------------------------------------------------------
  // 查询
  // -------------------------------------------------------------------------

  function todoRow(todoId: Id): TodoRow | undefined {
    return store.get<TodoRow>('SELECT * FROM todos WHERE id = ?', todoId)
  }

  function meetingRow(meetingId: Id): MeetingRow | undefined {
    return store.get<MeetingRow>('SELECT * FROM meetings WHERE id = ?', meetingId)
  }

  function approvalRow(approvalId: Id): ApprovalRow | undefined {
    return store.get<ApprovalRow>('SELECT * FROM approvals WHERE id = ?', approvalId)
  }

  function acceptanceRow(acceptanceId: Id): AcceptanceRow | undefined {
    return store.get<AcceptanceRow>('SELECT * FROM acceptances WHERE id = ?', acceptanceId)
  }

  function pendingTodoRowForLeader(leaderId: Id): TodoRow | undefined {
    return store.get<TodoRow>(
      "SELECT * FROM todos WHERE leader_id = ? AND status = 'pending' ORDER BY created_at, rowid LIMIT 1",
      leaderId,
    )
  }

  // -------------------------------------------------------------------------
  // 写辅助（调用方负责包在 store.tx 里）
  // -------------------------------------------------------------------------

  /**
   * 落一条 pending 待办。每 leader 一条在这里统一校验：
   * 冲突时抛 LEADER_HAS_PENDING，外层事务会把同一操作里已建的房间/记录一起回滚。
   */
  function raiseTodo(kind: TodoKind, leaderId: Id, title: string, refId?: Id, context?: Record<string, unknown>): Todo {
    const existing = pendingTodoRowForLeader(leaderId)
    if (existing) {
      throw new TodoError(
        'LEADER_HAS_PENDING',
        `leader ${leaderId} 已有未完成待办 ${existing.id}（${existing.kind}：${existing.title}）`,
        {
          hint: '先完成当前待办（会议结束 / 审批决定 / 验收决定），平台不做排队。',
          retryable: false,
        },
      )
    }
    const todo: Todo = {
      id: newId('td'),
      kind,
      leaderId,
      title,
      status: 'pending',
      ...(refId ? { refId } : {}),
      context: JSON.stringify(context ?? {}),
      createdAt: now(),
    }
    store.run(
      `INSERT INTO todos (id, kind, leader_id, title, status, ref_id, context, created_at, resolved_at)
       VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
      todo.id,
      todo.kind,
      todo.leaderId,
      todo.title,
      todo.status,
      refId ?? null,
      todo.context ?? '{}',
      todo.createdAt,
      null,
    )
    return todo
  }

  /** 按 id resolve；已完成直接返回（幂等，不刷新 resolvedAt）。 */
  function resolveTodoById(todoId: Id): Todo {
    const row = todoRow(todoId)
    if (!row) {
      throw new TodoError('TODO_NOT_FOUND', `待办不存在：${todoId}`, {
        hint: '先 list() 查当前待办。',
      })
    }
    if (row.status === 'done') return todoFromRow(row)
    const resolvedAt = now()
    store.run("UPDATE todos SET status = 'done', resolved_at = ? WHERE id = ?", resolvedAt, row.id)
    return todoFromRow({ ...row, status: 'done', resolved_at: resolvedAt })
  }

  /** 按业务对象 resolve 对应待办；找不到说明状态已不一致，直接报错由事务回滚。 */
  function resolveTodoByRef(kind: TodoKind, refId: Id): Todo {
    const row = store.get<TodoRow>(
      'SELECT * FROM todos WHERE kind = ? AND ref_id = ? ORDER BY created_at DESC, rowid DESC LIMIT 1',
      kind,
      refId,
    )
    if (!row) {
      throw new TodoError('TODO_NOT_FOUND', `${kind} ${refId} 没有对应的待办`, {
        hint: '待办与业务对象不一致，检查是否绕过 todos 模块直接写了 meetings / approvals / acceptances。',
      })
    }
    return resolveTodoById(row.id)
  }

  // -------------------------------------------------------------------------
  // 房间辅助（rooms 是唯一入口）
  // -------------------------------------------------------------------------

  function roomError(action: string, result: Extract<RoomResult<object>, { ok: false }>): TodoError {
    return new TodoError('ROOM_ERROR', `${action}失败（${result.code}）：${result.message}`, {
      hint: result.hint ?? '检查房间与成员参数。',
      retryable: false,
    })
  }

  /** 建房间并逐个加成员。必须在 store.tx 内调用，失败由外层回滚。 */
  function createRoomWithMembers(
    kind: 'meeting' | 'acceptance',
    title: string,
    members: readonly TodoMemberInput[],
    requirementId?: Id,
  ): Room {
    const created = rooms.createRoom({ kind, title, requirementId })
    if (!created.ok) throw roomError(`创建${kind === 'meeting' ? '会议' : '验收'}房间`, created)
    const room = created.room
    for (const member of members) {
      const added = rooms.addMember(room.id, {
        role: member.role,
        displayName: member.displayName,
        agentId: member.agentId,
      })
      if (!added.ok) throw roomError(`给房间 ${room.id} 加成员「${member.displayName}」`, added)
    }
    return room
  }

  // -------------------------------------------------------------------------
  // 通用查询
  // -------------------------------------------------------------------------

  function get(todoId: Id): Todo | null {
    const row = todoRow(todoId)
    return row ? todoFromRow(row) : null
  }

  function list(filter: TodoFilter = {}): Todo[] {
    const where: string[] = []
    const params: string[] = []
    if (filter.leaderId) {
      where.push('leader_id = ?')
      params.push(filter.leaderId)
    }
    if (filter.kind) {
      where.push('kind = ?')
      params.push(filter.kind)
    }
    if (filter.status) {
      where.push('status = ?')
      params.push(filter.status)
    }
    let sql = 'SELECT * FROM todos'
    if (where.length > 0) sql += ` WHERE ${where.join(' AND ')}`
    sql += ' ORDER BY created_at, rowid'
    const todos = store.all<TodoRow>(sql, ...params).map(todoFromRow)

    if (filter.status === 'done') return sortDone(todos)
    if (filter.status === 'pending') return sortPending(todos)
    // 不筛状态：pending 在前（会议 → 审批 → 验收 → 知会），已完成在后（时间倒序）。
    return [
      ...sortPending(todos.filter((todo) => todo.status === 'pending')),
      ...sortDone(todos.filter((todo) => todo.status === 'done')),
    ]
  }

  function pendingForLeader(leaderId: Id): Todo | null {
    const id = requireId(leaderId, 'leaderId')
    const row = pendingTodoRowForLeader(id)
    return row ? todoFromRow(row) : null
  }

  function resolve(todoId: Id): Todo {
    const id = requireId(todoId, 'todoId')
    return store.tx(() => resolveTodoById(id))
  }

  // -------------------------------------------------------------------------
  // 会议
  // -------------------------------------------------------------------------

  function requestMeeting(input: RequestMeetingInput): { meeting: Meeting; room: Room; todo: Todo } {
    const leaderId = requireId(input?.leaderId, 'leaderId')
    const title = requireText(input?.title, 'title')
    const requirementId = optionalId(input?.requirementId)
    const members = requireMembers(input?.members)

    return store.tx(() => {
      // 房间与待办同一事务：leader 已有 pending 时，房间、成员一起回滚。
      const room = createRoomWithMembers('meeting', title, members, requirementId)
      const meeting: Meeting = {
        id: newId('mt'),
        roomId: room.id,
        leaderId,
        ...(requirementId ? { requirementId } : {}),
        title,
        status: 'open',
        createdAt: now(),
      }
      store.run(
        `INSERT INTO meetings (id, room_id, leader_id, requirement_id, title, status, created_at, closed_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
        meeting.id,
        meeting.roomId,
        meeting.leaderId,
        meeting.requirementId ?? null,
        meeting.title,
        meeting.status,
        meeting.createdAt,
        null,
      )
      const todo = raiseTodo('meeting', leaderId, title, meeting.id, {
        roomId: room.id,
        meetingId: meeting.id,
        ...(requirementId ? { requirementId } : {}),
      })
      return { meeting, room, todo }
    })
  }

  function closeMeeting(meetingId: Id): { meeting: Meeting; room: Room; todo: Todo } {
    const id = requireId(meetingId, 'meetingId')
    return store.tx(() => {
      const row = meetingRow(id)
      if (!row) {
        throw new TodoError('MEETING_NOT_FOUND', `会议不存在：${id}`, {
          hint: '用 listMeetings() 查当前会议。',
        })
      }
      let meeting = meetingFromRow(row)
      const room = rooms.getRoom(meeting.roomId)
      if (!room) {
        throw new TodoError('ROOM_ERROR', `会议 ${id} 的房间 ${meeting.roomId} 不存在`)
      }
      let closedRoom = room
      if (meeting.status !== 'closed') {
        const closed = rooms.closeRoom(meeting.roomId)
        if (!closed.ok) throw roomError(`关闭会议房间 ${meeting.roomId}`, closed)
        closedRoom = closed.room
        const closedAt = now()
        store.run(
          "UPDATE meetings SET status = 'closed', closed_at = ? WHERE id = ?",
          closedAt,
          meeting.id,
        )
        meeting = { ...meeting, status: 'closed', closedAt }
      }
      const todo = resolveTodoByRef('meeting', meeting.id)
      return { meeting, room: closedRoom, todo }
    })
  }

  function getMeeting(id: Id): Meeting | null {
    const row = meetingRow(id)
    return row ? meetingFromRow(row) : null
  }

  function listMeetings(filter: MeetingFilter = {}): Meeting[] {
    const where: string[] = []
    const params: string[] = []
    if (filter.status) {
      where.push('status = ?')
      params.push(filter.status)
    }
    let sql = 'SELECT * FROM meetings'
    if (where.length > 0) sql += ` WHERE ${where.join(' AND ')}`
    sql += ' ORDER BY created_at, rowid'
    return store.all<MeetingRow>(sql, ...params).map(meetingFromRow)
  }

  // -------------------------------------------------------------------------
  // 审批
  // -------------------------------------------------------------------------

  function requestApproval(input: RequestApprovalInput): { approval: Approval; todo: Todo } {
    const requesterAgentId = requireId(input?.requesterAgentId, 'requesterAgentId')
    const leaderId = requireId(input?.leaderId, 'leaderId')
    const kind = requireText(input?.kind, 'kind')
    const deciderAgentId = optionalId(input?.deciderAgentId)
    const payload = encodePayload(input?.payload)

    return store.tx(() => {
      const approval: Approval = {
        id: newId('ap'),
        requesterAgentId,
        deciderAgentId,
        kind,
        payload,
        status: 'pending',
        createdAt: now(),
      }
      store.run(
        `INSERT INTO approvals
           (id, requester_agent_id, decider_agent_id, kind, payload, status, created_at, resolved_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
        approval.id,
        approval.requesterAgentId,
        approval.deciderAgentId ?? null,
        approval.kind,
        approval.payload,
        approval.status,
        approval.createdAt,
        null,
      )
      // 审批待办的一句话就是申请的 kind（如 exec / write / delete）。
      const todo = raiseTodo('approval', leaderId, `审批 · ${kind}`, approval.id, {
        approvalId: approval.id,
        ...(deciderAgentId ? { deciderAgentId } : {}),
      })
      return { approval, todo }
    })
  }

  function decideApproval(
    approvalId: Id,
    decision: 'approved' | 'rejected',
    deciderAgentId?: Id,
  ): { approval: Approval; todo: Todo } {
    if (decision !== 'approved' && decision !== 'rejected') {
      throw new TodoError('VALIDATION_ERROR', `decision 只能是 approved / rejected，收到 ${String(decision)}`)
    }
    const id = requireId(approvalId, 'approvalId')
    return store.tx(() => {
      const row = approvalRow(id)
      if (!row) {
        throw new TodoError('APPROVAL_NOT_FOUND', `审批不存在：${id}`, {
          hint: '先 requestApproval() 或从待办 refId 进入。',
        })
      }
      let approval = approvalFromRow(row)
      if (approval.status !== 'pending') {
        // 同一个决定重复提交视为幂等；改成另一个决定则拒绝。
        if (approval.status === decision) {
          const todo = resolveTodoByRef('approval', approval.id)
          return { approval, todo }
        }
        throw new TodoError(
          'APPROVAL_ALREADY_DECIDED',
          `审批 ${id} 已经是 ${approval.status}，不能再改为 ${decision}`,
          { hint: '审批决定不可逆；需要新的申请请重新 requestApproval。' },
        )
      }
      const resolvedAt = now()
      const nextDecider = optionalId(deciderAgentId) ?? approval.deciderAgentId
      store.run(
        "UPDATE approvals SET status = ?, decider_agent_id = ?, resolved_at = ? WHERE id = ?",
        decision,
        nextDecider ?? null,
        resolvedAt,
        approval.id,
      )
      approval = {
        ...approval,
        status: decision,
        deciderAgentId: nextDecider,
        resolvedAt,
      }
      const todo = resolveTodoByRef('approval', approval.id)
      return { approval, todo }
    })
  }

  function getApproval(id: Id): Approval | null {
    const row = approvalRow(id)
    return row ? approvalFromRow(row) : null
  }

  // -------------------------------------------------------------------------
  // 验收
  // -------------------------------------------------------------------------

  function submitAcceptance(input: SubmitAcceptanceInput): {
    acceptance: Acceptance
    room: Room
    todo: Todo
  } {
    const requirementId = requireId(input?.requirementId, 'requirementId')
    const leaderId = requireId(input?.leaderId, 'leaderId')
    const summary = requireText(input?.summary, 'summary')
    const branch = requireText(input?.branch, 'branch')
    const evidence = typeof input?.evidence === 'string' ? input.evidence : ''
    const members = requireMembers(input?.members)

    return store.tx(() => {
      const room = createRoomWithMembers(
        'acceptance',
        `验收 · ${requirementId}`,
        members,
        requirementId,
      )
      const acceptance: Acceptance = {
        id: newId('ac'),
        requirementId,
        leaderId,
        roomId: room.id,
        summary,
        branch,
        evidence,
        status: 'submitted',
        createdAt: now(),
      }
      store.run(
        `INSERT INTO acceptances
           (id, requirement_id, leader_id, room_id, summary, branch, evidence, status, created_at, resolved_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
        acceptance.id,
        acceptance.requirementId,
        acceptance.leaderId,
        room.id,
        acceptance.summary,
        acceptance.branch,
        acceptance.evidence,
        acceptance.status,
        acceptance.createdAt,
        null,
      )
      const todo = raiseTodo('acceptance', leaderId, summary, acceptance.id, {
        acceptanceId: acceptance.id,
        requirementId,
        roomId: room.id,
      })
      return { acceptance, room, todo }
    })
  }

  function decideAcceptance(
    acceptanceId: Id,
    decision: 'accepted' | 'rejected',
    bossMemberId?: Id,
  ): { acceptance: Acceptance; todo: Todo } {
    if (decision !== 'accepted' && decision !== 'rejected') {
      throw new TodoError('VALIDATION_ERROR', `decision 只能是 accepted / rejected，收到 ${String(decision)}`)
    }
    const id = requireId(acceptanceId, 'acceptanceId')
    const boss = optionalId(bossMemberId)
    return store.tx(() => {
      const row = acceptanceRow(id)
      if (!row) {
        throw new TodoError('ACCEPTANCE_NOT_FOUND', `验收不存在：${id}`, {
          hint: '先 submitAcceptance() 或从待办 refId 进入。',
        })
      }
      let acceptance = acceptanceFromRow(row)
      if (acceptance.status !== 'submitted') {
        if (acceptance.status === decision) {
          const todo = resolveTodoByRef('acceptance', acceptance.id)
          return { acceptance, todo }
        }
        throw new TodoError(
          'ACCEPTANCE_ALREADY_DECIDED',
          `验收 ${id} 已经是 ${acceptance.status}，不能再改为 ${decision}`,
          { hint: '验收结论不可逆；打回后需要重新 submitAcceptance 开新房间。' },
        )
      }
      // bossMemberId 来自入口层的身份校验；acceptances 没有该字段，不落库。
      if (boss && acceptance.roomId) {
        const member = rooms.getMemberInRoom(acceptance.roomId, boss)
        if (!member || member.role !== 'boss') {
          throw new TodoError(
            'VALIDATION_ERROR',
            `成员 ${boss} 不是验收房间 ${acceptance.roomId} 里的boss`,
            { hint: 'bossMemberId 必须是该验收房间的 boss 成员 id。' },
          )
        }
      }
      const resolvedAt = now()
      store.run(
        'UPDATE acceptances SET status = ?, resolved_at = ? WHERE id = ?',
        decision,
        resolvedAt,
        acceptance.id,
      )
      acceptance = { ...acceptance, status: decision, resolvedAt }
      // docs/design.md 附录 E：验收通过或打回都关闭验收房间；重交开新房间。
      if (acceptance.roomId) {
        const closed = rooms.closeRoom(acceptance.roomId)
        if (!closed.ok) throw roomError(`关闭验收房间 ${acceptance.roomId}`, closed)
      }
      const todo = resolveTodoByRef('acceptance', acceptance.id)
      return { acceptance, todo }
    })
  }

  function getAcceptance(id: Id): Acceptance | null {
    const row = acceptanceRow(id)
    return row ? acceptanceFromRow(row) : null
  }

  function listAcceptances(filter: AcceptanceFilter = {}): Acceptance[] {
    const where: string[] = []
    const params: string[] = []
    if (filter.requirementId) {
      where.push('requirement_id = ?')
      params.push(filter.requirementId)
    }
    if (filter.status) {
      where.push('status = ?')
      params.push(filter.status)
    }
    let sql = 'SELECT * FROM acceptances'
    if (where.length > 0) sql += ` WHERE ${where.join(' AND ')}`
    sql += ' ORDER BY created_at, rowid'
    return store.all<AcceptanceRow>(sql, ...params).map(acceptanceFromRow)
  }

  return {
    get,
    list,
    pendingForLeader,
    resolve,
    requestMeeting,
    closeMeeting,
    getMeeting,
    listMeetings,
    requestApproval,
    decideApproval,
    getApproval,
    submitAcceptance,
    decideAcceptance,
    getAcceptance,
    listAcceptances,
  }
}
