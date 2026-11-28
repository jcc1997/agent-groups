// 页面消费的最小数据契约。
// rooms / members / messages / agents 的形状对齐 hub 当前实现（hub/api.ts + platform/contracts.ts）；
// todos 的响应形状仍按宽松 normalize 处理，兼容 501 / 不可达时的 mock 回退。

/** boss 待办只有三类；知会不算待办，由 leader 在直聊房间里直接说。 */
export type TodoKind = 'meeting' | 'approval' | 'acceptance'
export type TodoStatus = 'pending' | 'done'
export type DataSource = 'api' | 'mock'

/** hub 随待办一起返回的直达上下文，页面用它直接跳房间，不用再查会议 / 验收。 */
export interface TodoContext {
  roomId?: string
  requirementId?: string
  /** 验收待办指向的验收记录；验收房间卡片靠它在 roomId 命中后拉详情。 */
  acceptanceId?: string
}

export interface TodoItem {
  id: string
  kind: TodoKind
  leaderId?: string
  leaderName: string
  title: string
  createdAt: string
  status: TodoStatus
  refId?: string
  context?: TodoContext
  result?: string
  resolvedAt?: string
}

export interface TodosSnapshot {
  pending: TodoItem[]
  completed: TodoItem[]
}

export type RoomKind = 'meeting' | 'work' | 'direct' | 'acceptance' | 'multi_leader'
export type RoomStatus = 'open' | 'closing' | 'closed'
export type MemberRole = 'boss' | 'leader' | 'niuma'

/** hub 返回的房间投影。 */
export interface RoomInfo {
  id: string
  kind: RoomKind
  title: string
  status: RoomStatus
  createdAt: string
}

/** hub 返回的成员投影。 */
export interface RoomMember {
  id: string
  roomId: string
  role: MemberRole
  displayName: string
  agentId?: string
}

export type AgentStatus = 'starting' | 'idle' | 'running' | 'offline' | 'error'
export type AgentRole = 'leader' | 'niuma'

export interface AgentHealth {
  state: 'ok' | 'stalled'
  since?: string
}

export interface AgentSummary {
  id: string
  name: string
  role: AgentRole
  status: AgentStatus
  health?: AgentHealth
}

export type ChatAuthorRole = 'boss' | 'leader' | 'system'

/** hub 里的一条房间层消息（authorId 是成员 id，system 固定 'system'）。 */
export interface RawRoomMessage {
  id: string
  roomId: string
  seq: number
  authorId: string
  text: string
  ts: string
}

/** 页面渲染用：已把 authorId 解析成角色与显示名。 */
export interface ChatMessage {
  id: string
  seq: number
  authorId: string
  authorRole: ChatAuthorRole
  authorName: string
  text: string
  ts: string
}

/** 实时通道状态：SSE 可用就用 SSE，否则静默降级到轮询。 */
export type RealtimeTransport = 'sse' | 'polling'

/** 验收结论：submitted 待boss裁决，accepted / rejected 已裁决且不可逆。 */
export type AcceptanceStatus = 'submitted' | 'accepted' | 'rejected'
export type AcceptanceDecision = 'accepted' | 'rejected'

/** hub 返回的验收投影（platform/contracts.ts Acceptance）。 */
export interface Acceptance {
  id: string
  requirementId: string
  leaderId: string
  roomId?: string
  summary: string
  branch: string
  evidence: string
  status: AcceptanceStatus
  createdAt: string
  resolvedAt?: string
}

export interface ApiLoad<T> {
  data: T
  source: DataSource
  /** 使用 mock 时的可读原因，页面会显示出来，避免静默降级。 */
  note?: string
}
