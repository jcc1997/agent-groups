import type { Agent, AgentStatus, Room, Todo, TodoKind } from '../api/types'

export const ROOM_LABELS: Record<string, string> = {
  direct: '直聊',
  meeting: '会议',
  acceptance: '验收',
}

export function roomKindLabel(kind: string): string {
  return ROOM_LABELS[kind] ?? kind
}

/** Presence is actual agent activity; meeting is an attention tag, not a status. */
export type AgentPresence = 'idle' | 'working'

export function agentPresence(agent: Agent): AgentPresence {
  const status = displayStatus(agent)
  return status === 'busy' || status === 'starting' || status === 'unreplied' ? 'working' : 'idle'
}

export function agentStatusLabel(agent: Agent): string {
  return statusLabel(agent.status, agent.statusRaw)
}

export function statusLabel(status: AgentStatus, raw?: string): string {
  switch (status) {
    case 'idle':
      if (raw === 'created') return '待启动'
      if (raw === 'ready') return '就绪'
      return '空闲'
    case 'busy':
      return '忙碌'
    case 'starting':
      return '启动中'
    case 'stopped':
      return '已停止'
    case 'offline':
      return '离线'
    case 'stalled':
      return '无响应'
    case 'error':
      return '异常'
    case 'unreplied':
      return '未回复'
    default:
      return raw || '未知'
  }
}

export function agentStatusDot(status: AgentStatus): 'busy' | 'idle' | 'off' | 'stalled' {
  if (status === 'busy' || status === 'starting') return 'busy'
  if (status === 'idle') return 'idle'
  if (status === 'stalled' || status === 'unreplied') return 'stalled'
  return 'off'
}

export function agentStatusTone(status: AgentStatus): 'ok' | 'warn' | 'bad' | 'off' {
  if (status === 'idle' || status === 'busy' || status === 'starting') return 'ok'
  if (status === 'stalled' || status === 'unreplied') return 'warn'
  if (status === 'error') return 'bad'
  return 'off'
}

/** Niuma/worker rows for a leader (role != leader, leaderId matches). */
export function workersOf(agents: Agent[], leaderId: string): Agent[] {
  return agents.filter((agent) => agent.leaderId === leaderId && agent.role !== 'leader')
}

export function leadersOf(agents: Agent[]): Agent[] {
  return agents.filter((agent) => agent.role !== 'niuma')
}

export function isWorker(agent: Agent): boolean {
  return agent.role !== 'leader'
}

export const WORKER_ROLE_LABELS: Record<string, string> = {
  dev: '开发',
  qa: 'QA',
  general: '通用',
  niuma: 'niuma',
}

export function workerRoleLabel(role: string | undefined): string {
  if (!role) return 'niuma'
  return WORKER_ROLE_LABELS[role] ?? role
}

/** Human-readable team inheritance note (Stage1 team.md: niuma 继承 leader). */
export const TEAM_INHERITANCE_NOTE =
  'niuma 继承所属 leader 的 runtime 默认配置与权限；Skills 由 leader 从共享仓库单独选择，不继承；单独修改只影响该 niuma。'

/** Agent.status may lag the D2 §8.1 lastTurn projection; prefer the explicit one. */
export function displayStatus(agent: Agent): AgentStatus {
  if (agent.lastTurn?.status === 'deliveredNoReply' || agent.lastTurn?.status === 'delivered_no_reply') {
    return 'unreplied'
  }
  return agent.status
}

export function isRuntimeReadyStatus(status: AgentStatus): boolean {
  return status === 'busy' || status === 'idle' || status === 'starting'
}

export const TODO_LABELS: Record<TodoKind, string> = {
  meeting: '会议',
  approval: '审批',
  acceptance: '验收',
  other: '待办',
}

export function todoLabel(kind: TodoKind): string {
  return TODO_LABELS[kind] ?? '待办'
}

export function isTodoAlert(todo: Todo): boolean {
  return todo.status === 'pending' && (todo.kind === 'approval' || todo.kind === 'acceptance')
}

/** Direct room for a leader: prefer the room the agent itself reports. */
export function findDirectRoom(rooms: Room[], agent: Agent): Room | undefined {
  if (agent.directRoomId) {
    const direct = rooms.find((room) => room.id === agent.directRoomId)
    if (direct) return direct
  }
  const matched = rooms.find(
    (room) => room.kind === 'direct' && (room.agentId === agent.id || room.members.includes(agent.id)),
  )
  if (matched) return matched
  // rooms loaded via /rooms?agentId= are already scoped to this agent.
  return rooms.find((room) => room.kind === 'direct')
}

/** First open room of a kind (acceptance / meeting tabs). */
export function findOpenRoom(rooms: Room[], kind: string): Room | undefined {
  return rooms.find((room) => room.kind === kind && room.status !== 'closed')
}

export function findRoomById(rooms: Room[], id: string | undefined): Room | undefined {
  if (!id) return undefined
  return rooms.find((room) => room.id === id)
}

/** Pending todo for one leader (at most one per Stage 1 rule). */
export function pendingTodoFor(todos: Todo[], agentId: string): Todo | undefined {
  return todos.find((todo) => todo.status === 'pending' && todo.agentId === agentId)
}

export function isRoomClosed(room: Room | undefined): boolean {
  return !room || room.status === 'closed' || room.status === 'ended'
}
