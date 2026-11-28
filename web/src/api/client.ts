import { sortCompleted, sortPending } from './format.ts'
import { mockTodos } from './mock.ts'
import type {
  Acceptance,
  AcceptanceDecision,
  AcceptanceStatus,
  AgentRole,
  AgentStatus,
  AgentSummary,
  ApiLoad,
  ChatAuthorRole,
  ChatMessage,
  MemberRole,
  RawRoomMessage,
  RoomInfo,
  RoomKind,
  RoomMember,
  RoomStatus,
  TodoContext,
  TodoItem,
  TodoKind,
  TodoStatus,
  TodosSnapshot,
} from './types.ts'

const ROOMS_ENDPOINT = '/api/rooms'
const AGENTS_ENDPOINT = '/api/agents'
const TODO_ENDPOINT = '/api/todos'
const ACCEPTANCE_ENDPOINT = '/api/acceptances'
const REQUEST_TIMEOUT_MS = 5000
/** hub 的 GET messages 上限 200，首屏一次读满。 */
const MESSAGE_PAGE_LIMIT = 200

export class ApiError extends Error {
  readonly status?: number
  readonly code?: string
  readonly hint?: string

  constructor(message: string, options: { status?: number; code?: string; hint?: string } = {}) {
    super(message)
    this.name = 'ApiError'
    this.status = options.status
    this.code = options.code
    this.hint = options.hint
  }
}

/** 把任意异常统一成页面可直接展示的结构化错误。 */
export function toApiError(error: unknown, fallback = '请求失败，请稍后重试。'): ApiError {
  if (error instanceof ApiError) return error
  if (error instanceof Error) return new ApiError(error.message || fallback, { code: 'CLIENT' })
  return new ApiError(fallback, { code: 'CLIENT' })
}

type JsonRecord = Record<string, unknown>

function isRecord(value: unknown): value is JsonRecord {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function readString(record: JsonRecord, keys: string[]): string | undefined {
  for (const key of keys) {
    const value = record[key]
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return undefined
}

/** 保留原始空白（消息正文不能 trim 掉换行和缩进），但全空白视为缺失。 */
function readRawString(record: JsonRecord, keys: string[]): string | undefined {
  for (const key of keys) {
    const value = record[key]
    if (typeof value === 'string' && value.trim()) return value
  }
  return undefined
}

function readNumber(record: JsonRecord, keys: string[]): number | undefined {
  for (const key of keys) {
    const value = record[key]
    if (typeof value === 'number' && Number.isFinite(value)) return value
    if (typeof value === 'string' && value.trim() && Number.isFinite(Number(value))) return Number(value)
  }
  return undefined
}

function readNestedString(record: JsonRecord, key: string, nestedKeys: string[]): string | undefined {
  const nested = record[key]
  return isRecord(nested) ? readString(nested, nestedKeys) : undefined
}

/**
 * 待办的 context 由 hub 提供：新版本直接给对象，旧版本 / 落库原样给 JSON 字符串。
 * 两种都收，解析不出任何可跳转字段就当作没有，绝不猜。
 */
function normalizeTodoContext(record: JsonRecord): TodoContext | undefined {
  let raw: unknown = record.context
  if (typeof raw === 'string') {
    if (!raw.trim()) return undefined
    try {
      raw = JSON.parse(raw) as unknown
    } catch {
      return undefined
    }
  }
  if (!isRecord(raw)) return undefined
  const roomId = readString(raw, ['roomId', 'room_id'])
  const requirementId = readString(raw, ['requirementId', 'requirement_id'])
  const acceptanceId = readString(raw, ['acceptanceId', 'acceptance_id'])
  if (!roomId && !requirementId && !acceptanceId) return undefined
  return {
    ...(roomId ? { roomId } : {}),
    ...(requirementId ? { requirementId } : {}),
    ...(acceptanceId ? { acceptanceId } : {}),
  }
}

interface ErrorDetail {
  code?: string
  message?: string
  hint?: string
}

function readErrorDetail(body: unknown): ErrorDetail | null {
  if (!isRecord(body)) return null
  const error = body.error
  if (typeof error === 'string') return { message: error }
  if (isRecord(error)) {
    const detail: ErrorDetail = {
      code: readString(error, ['code']),
      message: readString(error, ['message', 'msg']),
      hint: readString(error, ['hint']),
    }
    return detail.code || detail.message || detail.hint ? detail : null
  }
  const message = readString(body, ['message', 'hint'])
  return message ? { message } : null
}

function errorReason(error: unknown): string {
  if (error instanceof Error) {
    if (error.name === 'AbortError') return '请求超时'
    return error.message || error.name
  }
  return String(error)
}

interface RequestOptions {
  method?: 'GET' | 'POST'
  body?: unknown
}

async function requestJson(path: string, options: RequestOptions = {}): Promise<unknown> {
  const method = options.method ?? 'GET'
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), REQUEST_TIMEOUT_MS)
  let response: Response
  try {
    response = await fetch(path, {
      method,
      headers: {
        accept: 'application/json',
        ...(options.body === undefined ? {} : { 'content-type': 'application/json' }),
      },
      body: options.body === undefined ? undefined : JSON.stringify(options.body),
      signal: controller.signal,
    })
  } catch (error) {
    const timedOut = error instanceof Error && error.name === 'AbortError'
    throw new ApiError(`${method} ${path} 不可达（${errorReason(error)}）`, {
      code: timedOut ? 'TIMEOUT' : 'NETWORK',
      hint: '确认 hub 已启动（npm run hub），或稍后重试。',
    })
  } finally {
    clearTimeout(timer)
  }

  let text = ''
  try {
    text = await response.text()
  } catch (error) {
    throw new ApiError(`${method} ${path} 响应读取失败（${errorReason(error)}）`, { code: 'NETWORK' })
  }
  let body: unknown = null
  if (text) {
    try {
      body = JSON.parse(text) as unknown
    } catch {
      body = null
    }
  }

  if (!response.ok) {
    const detail = readErrorDetail(body)
    const suffix = detail?.message ? `：${detail.message}` : ''
    throw new ApiError(`${method} ${path} 失败（HTTP ${response.status}）${suffix}`, {
      status: response.status,
      code: detail?.code ?? `HTTP_${response.status}`,
      hint: detail?.hint,
    })
  }
  return body
}

/** 兼容 `[...]`、`{ key: [...] }`、`{ data: { key: [...] } }` 三种外形。 */
function readList(body: unknown, keys: string[]): unknown[] | null {
  if (Array.isArray(body)) return body
  if (!isRecord(body)) return null
  for (const key of keys) {
    const value = body[key]
    if (Array.isArray(value)) return value
  }
  if (isRecord(body.data)) {
    for (const key of keys) {
      const value = body.data[key]
      if (Array.isArray(value)) return value
    }
  }
  return null
}

function readItem(body: unknown, key: string): unknown {
  if (!isRecord(body)) return undefined
  if (body[key] !== undefined) return body[key]
  if (isRecord(body.data)) return body.data[key]
  return undefined
}

function isRoomKind(value: string): value is RoomKind {
  return (
    value === 'meeting' ||
    value === 'work' ||
    value === 'direct' ||
    value === 'acceptance' ||
    value === 'multi_leader'
  )
}

function isRoomStatus(value: string): value is RoomStatus {
  return value === 'open' || value === 'closing' || value === 'closed'
}

function isMemberRole(value: string): value is MemberRole {
  return value === 'boss' || value === 'leader' || value === 'niuma'
}

function isAgentStatus(value: string): value is AgentStatus {
  return (
    value === 'starting' || value === 'idle' || value === 'running' || value === 'offline' || value === 'error'
  )
}

function normalizeRoom(raw: unknown): RoomInfo | null {
  if (!isRecord(raw)) return null
  const id = readString(raw, ['id'])
  if (!id) return null
  const rawKind = readString(raw, ['kind', 'type']) ?? 'direct'
  const rawStatus = readString(raw, ['status']) ?? 'open'
  return {
    id,
    kind: isRoomKind(rawKind) ? rawKind : 'direct',
    title: readString(raw, ['title', 'name']) ?? id,
    status: isRoomStatus(rawStatus) ? rawStatus : 'open',
    createdAt: readString(raw, ['createdAt', 'created_at']) ?? '',
  }
}

function normalizeMember(raw: unknown): RoomMember | null {
  if (!isRecord(raw)) return null
  const id = readString(raw, ['id'])
  const roomId = readString(raw, ['roomId', 'room_id'])
  if (!id || !roomId) return null
  const rawRole = readString(raw, ['role']) ?? ''
  return {
    id,
    roomId,
    role: isMemberRole(rawRole) ? rawRole : 'leader',
    displayName: readString(raw, ['displayName', 'display_name', 'name']) ?? id,
    agentId: readString(raw, ['agentId', 'agent_id']),
  }
}

function normalizeMessage(raw: unknown, index: number, roomId: string): RawRoomMessage | null {
  if (!isRecord(raw)) return null
  const text = readRawString(raw, ['text', 'content', 'body'])
  if (!text) return null
  const authorId = readString(raw, ['authorId', 'author_id']) ?? 'leader'
  return {
    id: readString(raw, ['id']) ?? `message-${index}`,
    roomId: readString(raw, ['roomId', 'room_id']) ?? roomId,
    seq: readNumber(raw, ['seq']) ?? index + 1,
    authorId,
    text,
    ts: readString(raw, ['ts', 'createdAt', 'created_at', 'time']) ?? new Date().toISOString(),
  }
}

function normalizeAgent(raw: unknown): AgentSummary | null {
  if (!isRecord(raw)) return null
  const id = readString(raw, ['id'])
  if (!id) return null
  const rawRole = readString(raw, ['role']) ?? 'leader'
  const role: AgentRole = rawRole === 'niuma' ? 'niuma' : 'leader'
  const rawStatus = readString(raw, ['status']) ?? 'offline'
  const healthRaw = (raw as Record<string, unknown>).health
  const health = isRecord(healthRaw) && readString(healthRaw, ['state']) === 'stalled'
    ? { state: 'stalled' as const, since: readString(healthRaw, ['since']) ?? undefined }
    : { state: 'ok' as const }
  return {
    id,
    name: readString(raw, ['name', 'displayName']) ?? id,
    role,
    status: isAgentStatus(rawStatus) ? rawStatus : 'offline',
    health,
  }
}

// ---------------------------------------------------------------------------
// 房间 / 成员 / 消息
// ---------------------------------------------------------------------------

/** `GET /api/rooms`：返回全部房间，调用方自己按 kind 过滤。 */
export async function loadRooms(): Promise<RoomInfo[]> {
  const body = await requestJson(ROOMS_ENDPOINT)
  const raw = readList(body, ['rooms'])
  if (!raw) {
    throw new ApiError(`GET ${ROOMS_ENDPOINT} 返回结构不符合预期（缺少 rooms 列表）`, {
      code: 'BAD_RESPONSE',
    })
  }
  const rooms: RoomInfo[] = []
  for (const entry of raw) {
    const room = normalizeRoom(entry)
    if (room) rooms.push(room)
  }
  return rooms
}

/** `GET /api/rooms/:id/members`。 */
export async function loadRoomMembers(roomId: string): Promise<RoomMember[]> {
  const path = `/api/rooms/${encodeURIComponent(roomId)}/members`
  const body = await requestJson(path)
  const raw = readList(body, ['members'])
  if (!raw) {
    throw new ApiError(`GET ${path} 返回结构不符合预期（缺少 members 列表）`, { code: 'BAD_RESPONSE' })
  }
  const members: RoomMember[] = []
  for (const entry of raw) {
    const member = normalizeMember(entry)
    if (member) members.push(member)
  }
  return members
}

/** `GET /api/rooms/:id/messages?after=seq`，按 seq 升序返回。 */
export async function loadRoomMessages(roomId: string, afterSeq = 0): Promise<RawRoomMessage[]> {
  const after = Number.isFinite(afterSeq) ? Math.max(0, Math.floor(afterSeq)) : 0
  const path = `/api/rooms/${encodeURIComponent(roomId)}/messages?after=${after}&limit=${MESSAGE_PAGE_LIMIT}`
  const body = await requestJson(path)
  const raw = readList(body, ['messages'])
  if (!raw) {
    throw new ApiError(`GET ${path} 返回结构不符合预期（缺少 messages 列表）`, { code: 'BAD_RESPONSE' })
  }
  const messages: RawRoomMessage[] = []
  raw.forEach((entry, index) => {
    const message = normalizeMessage(entry, index, roomId)
    if (message) messages.push(message)
  })
  messages.sort((a, b) => a.seq - b.seq)
  return messages
}

/** `POST /api/rooms/:id/messages`：authorId 省略时 hub 自动用房间里的 boss 成员。 */
export async function sendRoomMessage(roomId: string, text: string): Promise<RawRoomMessage> {
  const path = `/api/rooms/${encodeURIComponent(roomId)}/messages`
  const body = await requestJson(path, { method: 'POST', body: { text } })
  const raw = readItem(body, 'message')
  const message = normalizeMessage(raw, 0, roomId)
  if (!message) {
    throw new ApiError(`POST ${path} 返回结构不符合预期（缺少 message）`, { code: 'BAD_RESPONSE' })
  }
  return message
}

/** `GET /api/agents`：只用于把成员绑定的 agent 状态显示出来。 */
export async function loadAgents(): Promise<AgentSummary[]> {
  const body = await requestJson(AGENTS_ENDPOINT)
  const raw = readList(body, ['agents'])
  if (!raw) {
    throw new ApiError(`GET ${AGENTS_ENDPOINT} 返回结构不符合预期（缺少 agents 列表）`, {
      code: 'BAD_RESPONSE',
    })
  }
  const agents: AgentSummary[] = []
  for (const entry of raw) {
    const agent = normalizeAgent(entry)
    if (agent) agents.push(agent)
  }
  return agents
}

/** 把消息的 authorId 解析成boss / leader / 系统，并带上显示名。 */
export function decorateMessages(
  rawMessages: RawRoomMessage[],
  members: RoomMember[],
  fallbackLeaderName: string,
): ChatMessage[] {
  const byId = new Map(members.map((member) => [member.id, member]))
  const decorated = rawMessages.map((raw) => {
    const author = byId.get(raw.authorId)
    const authorRole: ChatAuthorRole =
      raw.authorId === 'system' ? 'system' : raw.authorId === 'boss' || author?.role === 'boss' ? 'boss' : 'leader'
    const authorName =
      author?.displayName ??
      (raw.authorId === 'system'
        ? '系统'
        : raw.authorId === 'boss'
          ? 'boss'
          : fallbackLeaderName || '房间成员')
    return { ...raw, authorRole, authorName }
  })
  decorated.sort((a, b) => a.seq - b.seq)
  return decorated
}

/** 按 id 去重、按 seq 升序合并增量消息。 */
export function mergeChatMessages(current: ChatMessage[], incoming: ChatMessage[]): ChatMessage[] {
  if (incoming.length === 0) return current
  const byId = new Map(current.map((message) => [message.id, message]))
  for (const message of incoming) byId.set(message.id, message)
  return [...byId.values()].sort((a, b) => a.seq - b.seq)
}

export interface BusEvent {
  topic: string
  data: unknown
}

/** SSE 每帧 `data` 是 `{ topic, data }`（hub/server.ts + bus.publish）。 */
export function parseBusEvent(raw: string): BusEvent | null {
  let parsed: unknown
  try {
    parsed = JSON.parse(raw) as unknown
  } catch {
    return null
  }
  if (!isRecord(parsed)) return null
  const topic = readString(parsed, ['topic'])
  if (!topic) return null
  return { topic, data: parsed.data }
}

/** 从 SSE message 事件里取出房间消息。 */
export function readMessageFromEvent(data: unknown): RawRoomMessage | null {
  if (!isRecord(data)) return null
  const nested = isRecord(data.message) ? data.message : data
  return normalizeMessage(nested, 0, readString(nested, ['roomId', 'room_id']) ?? '')
}

/**
 * 旧的解析路径：待办的 refId 是业务对象 id（会议 / 验收），不是房间 id。
 * 现在优先用 `todo.context.roomId` 直达房间；context 缺房间时才回退到这里，
 * 解析失败返回 null，调用方用 refId 本身做「房间还没创建」占位兜底。
 */
export async function resolveTodoRoomId(todo: TodoItem): Promise<string | null> {
  if (!todo.refId) return null
  const route =
    todo.kind === 'meeting'
      ? `/api/meetings/${encodeURIComponent(todo.refId)}`
      : todo.kind === 'acceptance'
        ? `/api/acceptances/${encodeURIComponent(todo.refId)}`
        : null
  if (!route) return null
  try {
    const body = await requestJson(route)
    const entity = readItem(body, todo.kind === 'meeting' ? 'meeting' : 'acceptance')
    if (!isRecord(entity)) return null
    return readString(entity, ['roomId', 'room_id']) ?? null
  } catch {
    return null
  }
}

// ---------------------------------------------------------------------------
// 待办（接口 501 时回退 mock）
// ---------------------------------------------------------------------------

function isTodoKind(value: string): value is TodoKind {
  return value === 'meeting' || value === 'approval' || value === 'acceptance'
}

function normalizeTodo(raw: unknown, index: number): TodoItem | null {
  if (!isRecord(raw)) return null
  const rawKind = readString(raw, ['kind', 'type'])
  // 只认三类boss 待办；无法识别（旧数据里的 notice 等）直接跳过，不伪造成别类。
  if (!rawKind || !isTodoKind(rawKind)) return null
  const kind: TodoKind = rawKind
  const leaderNested = readNestedString(raw, 'leader', ['name', 'displayName'])
  const leaderName =
    readString(raw, ['leaderName', 'leader_name']) ??
    leaderNested ??
    (typeof raw.leader === 'string' && raw.leader.trim() ? raw.leader : undefined) ??
    readString(raw, ['leaderId', 'leader_id']) ??
    '未知 leader'
  const status: TodoStatus = raw.status === 'done' ? 'done' : 'pending'
  return {
    id: readString(raw, ['id']) ?? `todo-${index}`,
    kind,
    leaderId: readString(raw, ['leaderId', 'leader_id']),
    leaderName,
    title: readString(raw, ['title', 'summary', 'text']) ?? '未命名待办',
    createdAt: readString(raw, ['createdAt', 'created_at', 'ts']) ?? new Date().toISOString(),
    status,
    refId: readString(raw, ['refId', 'ref_id', 'roomId', 'room_id']),
    context: normalizeTodoContext(raw),
    result: readString(raw, ['result', 'outcome', 'resolution']),
    resolvedAt: readString(raw, ['resolvedAt', 'resolved_at']),
  }
}

function mapTodos(raw: unknown[], status?: TodoStatus): TodoItem[] {
  const todos: TodoItem[] = []
  raw.forEach((entry, index) => {
    const todo = normalizeTodo(entry, index)
    if (!todo) return
    if (status) todo.status = status
    todos.push(todo)
  })
  return todos
}

function splitTodos(all: TodoItem[]): TodosSnapshot {
  return {
    pending: sortPending(all.filter((todo) => todo.status !== 'done')),
    completed: sortCompleted(all.filter((todo) => todo.status === 'done')),
  }
}

/**
 * 兼容三种早期形态：
 * - `{ ok, data: { pending, completed } }`
 * - `{ pending, completed }`
 * - `Todo[]`（用 status 字段拆分）
 */
function normalizeTodos(body: unknown): TodosSnapshot | null {
  if (Array.isArray(body)) return splitTodos(mapTodos(body))
  if (!isRecord(body)) return null

  if (Array.isArray(body.data)) return splitTodos(mapTodos(body.data))
  const source = isRecord(body.data) ? body.data : body
  const pendingRaw = source.pending
  const completedRaw = source.completed

  if (Array.isArray(pendingRaw) || Array.isArray(completedRaw)) {
    const pending = Array.isArray(pendingRaw) ? mapTodos(pendingRaw, 'pending') : []
    const completed = Array.isArray(completedRaw) ? mapTodos(completedRaw, 'done') : []
    return {
      pending: sortPending(pending),
      completed: sortCompleted(completed),
    }
  }

  const todosRaw = source.todos
  if (Array.isArray(todosRaw)) return splitTodos(mapTodos(todosRaw))
  return null
}

function missingEndpointNote(endpoint: string, status: number): string {
  return `GET ${endpoint} 尚未实现（HTTP ${status}）；当前展示本地 mock，接口就绪后刷新即可切回。`
}

function unreachableNote(endpoint: string, error: unknown): string {
  return `GET ${endpoint} 不可达（${errorReason(error)}）；当前展示本地 mock。`
}

export async function loadTodos(): Promise<ApiLoad<TodosSnapshot>> {
  let response: Response
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), REQUEST_TIMEOUT_MS)
  try {
    response = await fetch(TODO_ENDPOINT, {
      headers: { accept: 'application/json' },
      signal: controller.signal,
    })
  } catch (error) {
    return { data: mockTodos(), source: 'mock', note: unreachableNote(TODO_ENDPOINT, error) }
  } finally {
    clearTimeout(timer)
  }

  let body: unknown = null
  const text = await response.text()
  if (text) {
    try {
      body = JSON.parse(text) as unknown
    } catch {
      body = null
    }
  }

  if (response.status === 404 || response.status === 405 || response.status === 501) {
    return {
      data: mockTodos(),
      source: 'mock',
      note: missingEndpointNote(TODO_ENDPOINT, response.status),
    }
  }
  if (!response.ok) {
    const detail = readErrorDetail(body)
    throw new ApiError(
      `GET ${TODO_ENDPOINT} 失败（HTTP ${response.status}）${detail?.message ? `：${detail.message}` : ''}`,
      { status: response.status, code: detail?.code, hint: detail?.hint },
    )
  }

  const snapshot = normalizeTodos(body)
  if (!snapshot) {
    throw new ApiError(`GET ${TODO_ENDPOINT} 返回结构不符合预期（需要 pending / completed 列表）`, {
      status: response.status,
      code: 'BAD_RESPONSE',
    })
  }
  return { data: snapshot, source: 'api' }
}

// ---------------------------------------------------------------------------
// 验收（验收房间里的卡片 + boss裁决）
// ---------------------------------------------------------------------------

function isAcceptanceStatus(value: string): value is AcceptanceStatus {
  return value === 'submitted' || value === 'accepted' || value === 'rejected'
}

function normalizeAcceptance(raw: unknown): Acceptance | null {
  if (!isRecord(raw)) return null
  const id = readString(raw, ['id'])
  if (!id) return null
  const rawStatus = readString(raw, ['status']) ?? 'submitted'
  return {
    id,
    requirementId: readString(raw, ['requirementId', 'requirement_id']) ?? '',
    leaderId: readString(raw, ['leaderId', 'leader_id']) ?? '',
    roomId: readString(raw, ['roomId', 'room_id']),
    summary: readString(raw, ['summary', 'title']) ?? '',
    branch: readString(raw, ['branch']) ?? '',
    evidence: readString(raw, ['evidence']) ?? '',
    status: isAcceptanceStatus(rawStatus) ? rawStatus : 'submitted',
    createdAt: readString(raw, ['createdAt', 'created_at']) ?? '',
    resolvedAt: readString(raw, ['resolvedAt', 'resolved_at']),
  }
}

/**
 * 在 `GET /api/todos` 的结果里找某个验收房间对应的待办。
 * 只认 `kind === 'acceptance'` 且 `context.roomId` 命中的记录（pending / done 都算）；
 * 同房间有多条时优先未完成的，其次取最新创建的一条，保证重交后不会串房间。
 */
export function findAcceptanceTodoForRoom(todos: TodoItem[], roomId: string): TodoItem | null {
  let best: TodoItem | null = null
  for (const todo of todos) {
    if (todo.kind !== 'acceptance') continue
    if (todo.context?.roomId !== roomId) continue
    if (!best) {
      best = todo
      continue
    }
    const todoPending = todo.status === 'pending'
    const bestPending = best.status === 'pending'
    if (todoPending !== bestPending) {
      if (todoPending) best = todo
      continue
    }
    if (todo.createdAt > best.createdAt) best = todo
  }
  return best
}

/** 验收待办 → 验收记录 id：新 hub 给 `context.acceptanceId`，旧 hub 只有 `refId`。 */
export function acceptanceIdOf(todo: TodoItem): string | null {
  if (todo.kind !== 'acceptance') return null
  return todo.context?.acceptanceId ?? todo.refId ?? null
}

/** `GET /api/acceptances/:id`。验收不存在（hub 返回 null）按 404 处理，调用方据此走空态。 */
export async function loadAcceptance(acceptanceId: string): Promise<Acceptance> {
  const path = `${ACCEPTANCE_ENDPOINT}/${encodeURIComponent(acceptanceId)}`
  const body = await requestJson(path)
  const raw = readItem(body, 'acceptance')
  if (raw === null || raw === undefined) {
    throw new ApiError(`GET ${path} 没有这条验收记录（${acceptanceId}）`, {
      status: 404,
      code: 'ACCEPTANCE_NOT_FOUND',
      hint: '验收可能已被删除，或待办指向的记录还没落库。',
    })
  }
  const acceptance = normalizeAcceptance(raw)
  if (!acceptance) {
    throw new ApiError(`GET ${path} 返回结构不符合预期（缺少 acceptance.id）`, { code: 'BAD_RESPONSE' })
  }
  return acceptance
}

/** `POST /api/acceptances/:id/decide`：只有 submitted 状态可以裁决，结论不可逆。 */
export async function decideAcceptance(
  acceptanceId: string,
  decision: AcceptanceDecision,
  reason?: string,
): Promise<Acceptance> {
  const path = `${ACCEPTANCE_ENDPOINT}/${encodeURIComponent(acceptanceId)}/decide`
  const payload: { decision: AcceptanceDecision; reason?: string } = { decision }
  const trimmedReason = reason?.trim()
  if (trimmedReason) payload.reason = trimmedReason
  const body = await requestJson(path, { method: 'POST', body: payload })
  const acceptance = normalizeAcceptance(readItem(body, 'acceptance'))
  if (!acceptance) {
    throw new ApiError(`POST ${path} 返回结构不符合预期（缺少 acceptance）`, { code: 'BAD_RESPONSE' })
  }
  return acceptance
}

/** 验收记录不存在（404 / 已删）与真正的失败区分开，页面据此决定空态还是错误面板。 */
export function isAcceptanceMissing(error: ApiError): boolean {
  return error.status === 404 || error.code === 'ACCEPTANCE_NOT_FOUND'
}
