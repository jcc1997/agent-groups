/** Human labels for Stage 4 M4 status values (D4 constants). */

const PROJECT_STATUS: Record<string, string> = {
  active: '进行中',
  archived: '已归档',
}

const REQUIREMENT_STATUS: Record<string, string> = {
  draft: '草稿',
  open: '进行中',
  accepting: '待验收',
  accepted: '已验收',
  rejected: '已打回',
  closed: '已关闭',
  cancelled: '已取消',
}

const TASK_STATUS: Record<string, string> = {
  backlog: '待开始',
  in_progress: '进行中',
  blocked: '阻塞',
  done: '已完成',
  cancelled: '已取消',
}

function labelOf(map: Record<string, string>, status: string): string {
  return map[status] ?? status
}

export function projectStatusLabel(status: string): string {
  return labelOf(PROJECT_STATUS, status)
}

export function requirementStatusLabel(status: string): string {
  return labelOf(REQUIREMENT_STATUS, status)
}

export function taskStatusLabel(status: string): string {
  return labelOf(TASK_STATUS, status)
}

export function requirementStatusTone(status: string): string {
  if (status === 'accepted' || status === 'closed') return 'done'
  if (status === 'rejected' || status === 'cancelled') return 'bad'
  if (status === 'accepting') return 'warn'
  return ''
}

export function taskStatusTone(status: string): string {
  if (status === 'done') return 'done'
  if (status === 'blocked') return 'bad'
  if (status === 'in_progress') return 'warn'
  return ''
}

export function formatBytes(bytes: number): string {
  if (!bytes) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}
