// 平台共享契约：所有模块与入口共用的类型。任何变更必须先经过 Lead。
export type Id = string
export type Timestamp = string

export type AgentRole = 'leader' | 'niuma'
export type AgentStatus = 'starting' | 'idle' | 'running' | 'offline' | 'error'

export interface Project {
  id: Id
  name: string
  description: string
  createdAt: Timestamp
}

export type RequirementStatus = 'open' | 'closed'

export interface Requirement {
  id: Id
  projectId: Id
  title: string
  description: string
  goal: string
  acceptance: string
  constraints: string
  ownerAgentId: Id
  status: RequirementStatus
  createdAt: Timestamp
  closedAt?: Timestamp
}

export type TaskStatus = 'todo' | 'in_progress' | 'done' | 'parked'

export interface TaskNote {
  authorId: Id
  text: string
  ts: Timestamp
}

export interface Task {
  id: Id
  requirementId: Id
  title: string
  description: string
  status: TaskStatus
  assigneeAgentId?: Id
  notes: TaskNote[]
  createdAt: Timestamp
  updatedAt: Timestamp
}

export type RoomKind = 'meeting' | 'work' | 'direct' | 'acceptance' | 'multi_leader'
export type RoomStatus = 'open' | 'closing' | 'closed'

export interface Room {
  id: Id
  kind: RoomKind
  title: string
  requirementId?: Id
  status: RoomStatus
  createdAt: Timestamp
  closedAt?: Timestamp
}

export type MemberRole = 'boss' | 'leader' | 'niuma'

export interface Member {
  id: Id
  roomId: Id
  agentId?: Id
  role: MemberRole
  displayName: string
}

export interface Message {
  id: Id
  roomId: Id
  seq: number
  threadRootId?: Id
  authorId: Id | 'boss' | 'system'
  text: string
  mentions: Id[]
  reference?: Id
  ts: Timestamp
}

export interface Thread {
  id: Id
  roomId: Id
  rootMessageId: Id
  followers: Id[]
}

export interface Cursor {
  scope: string // room:<roomId> 或 thread:<threadId>
  memberId: Id
  lastSeq: number
}

export interface Agent {
  id: Id
  name: string
  role: AgentRole
  leaderId?: Id
  status: AgentStatus
  agentDir: string
  sessionId?: Id
  createdAt: Timestamp
}

export type TodoKind = 'meeting' | 'approval' | 'acceptance'
export type TodoStatus = 'pending' | 'done'

export interface Todo {
  id: Id
  kind: TodoKind
  leaderId: Id
  title: string
  status: TodoStatus
  refId?: Id
  /** JSON：直达上下文（roomId / requirementId / meetingId / acceptanceId 等），前端不用二次查询。 */
  context?: string
  createdAt: Timestamp
  resolvedAt?: Timestamp
}

export interface Notice {
  id: Id
  agentId: Id
  kind: string
  payload: string // JSON
  priority: number
  status: 'pending' | 'delivered'
  createdAt: Timestamp
  deliveredAt?: Timestamp
}

export type SubscriptionState = 'idle' | 'catchingUp' | 'pushing'

export interface Subscription {
  agentId: Id
  memberId: Id
  roomId: Id
  state: SubscriptionState
  previousRoomId?: Id
  previousMemberId?: Id
  /** 切换递增；旧 epoch 的投递批次作废。 */
  epoch: number
  enteredAt: Timestamp
  updatedAt: Timestamp
  noticeFlushedAt?: Timestamp
}

export interface Delivery {
  id: Id
  agentId: Id
  memberId?: Id
  roomId: Id
  threadRootId?: Id
  messageIds: string // JSON 数组
  requestedMode: 'steer' | 'followup'
  appliedMode?: 'steer' | 'followup'
  degraded: boolean
  attempts: number
  lastError?: string
  status: 'queued' | 'sent' | 'applied' | 'failed'
  createdAt: Timestamp
}

export interface Approval {
  id: Id
  requesterAgentId: Id
  deciderAgentId?: Id
  kind: string
  payload: string
  status: 'pending' | 'approved' | 'rejected'
  createdAt: Timestamp
  resolvedAt?: Timestamp
}

export interface Acceptance {
  id: Id
  requirementId: Id
  leaderId: Id
  roomId?: Id
  summary: string
  branch: string
  evidence: string
  status: 'submitted' | 'accepted' | 'rejected'
  createdAt: Timestamp
  resolvedAt?: Timestamp
}

export interface Meeting {
  id: Id
  roomId: Id
  leaderId: Id
  requirementId?: Id
  title: string
  status: 'open' | 'closed'
  createdAt: Timestamp
  closedAt?: Timestamp
}

export interface Image {
  id: Id
  projectId: Id
  tag: string
  ref?: string
  createdAt: Timestamp
}

export interface Container {
  id: Id
  projectId: Id
  imageId: Id
  mode: 'mount' | 'clone'
  ref?: string
  status: 'created' | 'running' | 'stopped' | 'removed'
  ports: string
  createdBy: Id
  createdAt: Timestamp
}

export interface Worktree {
  id: Id
  projectId: Id
  agentId: Id
  branch: string
  path: string
  createdAt: Timestamp
}
