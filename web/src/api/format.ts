import type { AgentStatus, RoomKind, RoomStatus, TodoItem, TodoKind } from './types.ts'

export const TODO_KIND_LABEL: Record<TodoKind, string> = {
  meeting: '会议',
  approval: '审批',
  acceptance: '验收',
}

export const ROOM_KIND_LABEL: Record<RoomKind, string> = {
  meeting: '会议',
  work: '办公室',
  direct: '直聊',
  acceptance: '验收',
  multi_leader: '多 leader',
}

export const ROOM_STATUS_LABEL: Record<RoomStatus, string> = {
  open: '进行中',
  closing: '收尾中',
  closed: '已结束',
}

export const AGENT_STATUS_LABEL: Record<AgentStatus, string> = {
  starting: '启动中',
  idle: '空闲',
  running: '忙碌',
  offline: '离线',
  error: '异常',
}

/** 状态点的视觉语气：绿 / 黄 / 灰。 */
export const AGENT_STATUS_TONE: Record<AgentStatus, 'idle' | 'busy' | 'offline'> = {
  starting: 'busy',
  idle: 'idle',
  running: 'busy',
  offline: 'offline',
  error: 'offline',
}

const TODO_KIND_ORDER: Record<TodoKind, number> = {
  meeting: 0,
  approval: 1,
  acceptance: 2,
}

const clockFormatter = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
  hour12: false,
})

function pad2(value: number): string {
  return String(value).padStart(2, '0')
}

function timeOf(iso: string): number {
  const parsed = Date.parse(iso)
  return Number.isNaN(parsed) ? 0 : parsed
}

function parseDate(iso: string): Date | null {
  const date = new Date(iso)
  return Number.isNaN(date.getTime()) ? null : date
}

function sameDay(a: Date, b: Date): boolean {
  return (
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate()
  )
}

function shortDate(date: Date): string {
  return `${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}`
}

/** 待办按 会议 → 审批 → 验收；同类按创建时间正序。 */
export function sortPending(todos: TodoItem[]): TodoItem[] {
  return [...todos].sort((a, b) => {
    const byKind = TODO_KIND_ORDER[a.kind] - TODO_KIND_ORDER[b.kind]
    return byKind !== 0 ? byKind : timeOf(a.createdAt) - timeOf(b.createdAt)
  })
}

/** 已完成按时间倒序。 */
export function sortCompleted(todos: TodoItem[]): TodoItem[] {
  return [...todos].sort(
    (a, b) => timeOf(b.resolvedAt ?? b.createdAt) - timeOf(a.resolvedAt ?? a.createdAt),
  )
}

export function formatClock(iso: string): string {
  const date = parseDate(iso)
  return date ? clockFormatter.format(date) : '—'
}

export function formatTodoTime(iso: string): string {
  const date = parseDate(iso)
  if (!date) return '—'
  return sameDay(date, new Date()) ? clockFormatter.format(date) : `${shortDate(date)} ${clockFormatter.format(date)}`
}

export function formatCompletedTime(iso: string): string {
  const date = parseDate(iso)
  if (!date) return '—'
  const now = new Date()
  if (sameDay(date, now)) return `今天 ${clockFormatter.format(date)}`
  const yesterday = new Date(now)
  yesterday.setDate(now.getDate() - 1)
  if (sameDay(date, yesterday)) return `昨天 ${clockFormatter.format(date)}`
  return `${shortDate(date)} ${clockFormatter.format(date)}`
}

/** 列表里给 leader 名字做兜底：房间标题已经带了名字就不再重复。 */
export function roomTitleWithLeader(title: string, leaderName: string | undefined): string {
  if (!leaderName) return title
  if (!title.trim()) return leaderName
  return title.includes(leaderName) ? title : `${title} · ${leaderName}`
}

export function avatarText(name: string): string {
  const trimmed = name.trim()
  return trimmed ? trimmed.slice(0, 1).toUpperCase() : '?'
}
