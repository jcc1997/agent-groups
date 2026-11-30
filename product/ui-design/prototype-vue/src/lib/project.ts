import type { Leader, Task } from '../types'

/** Shared project/requirement view helpers used by both shells. */

export function taskStatusLabel(status: Task['status']): string {
  return status === 'done' ? '已完成' : status === 'in_progress' ? '进行中' : status === 'blocked' ? '阻塞' : '待开始'
}

export function requirementStatusLabel(status: string): string {
  return status === 'done' ? '已完成' : '进行中'
}

export function findLeader(leaders: Leader[], leaderId?: string): Leader | undefined {
  return leaderId ? leaders.find((leader) => leader.id === leaderId) : undefined
}
