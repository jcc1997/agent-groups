/** Human labels for Stage 4 M4 status values (D4 constants). */

const PROJECT_STATUS: Record<string, string> = {
  active: '进行中',
  archived: '已归档',
}

const ISSUE_STATUS: Record<string, string> = {
  draft: '草稿',
  discussing: '需求讨论 / 定稿中',
  ready: '定稿待做',
  in_progress: '进行中',
  accepted: '已完成',
  cancelled: '已取消',
  // Legacy stored/wire values follow work.DisplayIssueStatus (#71).
  open: '需求讨论 / 定稿中',
  accepting: '进行中',
  rejected: '进行中',
  closed: '已完成',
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

export function issueStatusLabel(status: string): string {
  return labelOf(ISSUE_STATUS, status)
}

export function taskStatusLabel(status: string): string {
  return labelOf(TASK_STATUS, status)
}

export function issueStatusTone(status: string): string {
  if (status === 'accepted' || status === 'closed') return 'done'
  if (status === 'rejected' || status === 'cancelled') return 'bad'
  if (status === 'accepting' || status === 'in_progress') return 'warn'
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
