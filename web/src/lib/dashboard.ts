import type { DashboardPendingRequest, DashboardRange, DashboardSeriesPoint } from '../api/dashboard'
import { formatMeetingTime } from './format'
import { pendingRequestKindLabel, pendingRequestTarget } from './issueDetail'

export interface DashboardChartPoint {
  at: string
  value: number
}

function trimNumber(value: number): string {
  const fixed = value >= 100 ? value.toFixed(0) : value >= 10 ? value.toFixed(1) : value.toFixed(2)
  return fixed.replace(/\.?0+$/, '')
}

/** Compact human-readable token total (exact value stays in the tooltip). */
export function formatTokenTotal(total: number): string {
  const value = Number.isFinite(total) ? Math.max(0, total) : 0
  if (value >= 1_000_000_000) return `${trimNumber(value / 1_000_000_000)}B`
  if (value >= 1_000_000) return `${trimNumber(value / 1_000_000)}M`
  if (value >= 1_000) return `${trimNumber(value / 1_000)}k`
  return String(Math.round(value))
}

/** Caption under an unknown runtime duration: uptime only starts recording at the next launch. */
export const UPTIME_UNKNOWN_LABEL = '未知'
export const UPTIME_UNKNOWN_HINT = '从下次启动起记录'
export const UPTIME_JUST_STARTED_LABEL = '刚启动'

/**
 * Runtime/session duration in seconds -> human-readable copy.
 * null/undefined (no start record, or old backend) is "未知", never 0 seconds.
 */
export function formatUptime(seconds: number | null | undefined): string {
  if (seconds === null || seconds === undefined || !Number.isFinite(seconds)) {
    return UPTIME_UNKNOWN_LABEL
  }
  const value = Math.max(0, Math.floor(seconds))
  // Zero means the runtime was just started, which is a real value, not unknown.
  if (value <= 0) return UPTIME_JUST_STARTED_LABEL
  if (value < 60) return `${value} 秒`
  const minutes = Math.floor(value / 60)
  if (minutes < 60) return `${minutes} 分钟`
  const hours = Math.floor(minutes / 60)
  const restMinutes = minutes % 60
  if (hours < 24) return restMinutes ? `${hours} 小时 ${restMinutes} 分` : `${hours} 小时`
  const days = Math.floor(hours / 24)
  const restHours = hours % 24
  return restHours ? `${days} 天 ${restHours} 小时` : `${days} 天`
}

/** How long a pending request has waited, relative to `now` (ms). */
export function formatWaitDuration(createdAt: string | undefined, now: number): string {
  const started = createdAt ? Date.parse(createdAt) : NaN
  if (!Number.isFinite(started)) return '—'
  const seconds = Math.max(0, Math.floor((now - started) / 1000))
  if (seconds < 60) return '刚刚'
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes} 分钟`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours} 小时`
  return `${Math.floor(hours / 24)} 天`
}

/** Prefer the server-formatted age ("2h"), else derive it from createdAt. */
export function pendingWaitLabel(item: DashboardPendingRequest, now: number): string {
  const age = (item.age ?? '').trim()
  if (age) return age
  return formatWaitDuration(item.createdAt, now)
}

const LEADER_STATUS_LABELS: Record<string, string> = {
  working: '工作中',
  busy: '工作中',
  running: '工作中',
  starting: '启动中',
  idle: '空闲',
  ready: '空闲',
  error: 'error',
  unreplied: 'error',
  stalled: 'stalled',
  stale: 'stalled',
  stopped: '已停止',
  offline: '已停止',
  archived: '已归档',
}

export function leaderStatusLabel(status: string | undefined, raw?: string): string {
  for (const value of [status, raw]) {
    const key = (value ?? '').trim().toLowerCase()
    if (key && LEADER_STATUS_LABELS[key]) return LEADER_STATUS_LABELS[key]
  }
  return (status ?? '').trim() || '未知'
}

export function leaderStatusDot(
  status: string | undefined,
): 'busy' | 'idle' | 'off' | 'stalled' {
  const key = (status ?? '').trim().toLowerCase()
  if (key === 'working' || key === 'busy' || key === 'starting' || key === 'running') return 'busy'
  if (key === 'idle' || key === 'ready') return 'idle'
  if (key === 'stalled' || key === 'stale' || key === 'unreplied') return 'stalled'
  return 'off'
}

export interface ChartGeometry {
  points: Array<{ x: number; y: number }>
  max: number
  flat: boolean
}

/** Map values into SVG coordinates; all-zero series flatten on the baseline. */
export function chartGeometry(
  values: readonly number[],
  width: number,
  height: number,
  padding = 8,
): ChartGeometry {
  const plotWidth = Math.max(1, width - padding * 2)
  const plotHeight = Math.max(1, height - padding * 2)
  const max = values.reduce((acc, value) => Math.max(acc, Number.isFinite(value) ? value : 0), 0)
  const flat = max <= 0
  const count = values.length
  const points = values.map((value, index) => {
    const x = count <= 1 ? padding + plotWidth / 2 : padding + (plotWidth * index) / (count - 1)
    const safe = Number.isFinite(value) ? Math.max(0, value) : 0
    const y = flat ? padding + plotHeight : padding + plotHeight - (plotHeight * safe) / max
    return { x, y }
  })
  return { points, max, flat }
}

export function seriesChartValues(
  points: readonly DashboardSeriesPoint[],
  metric: 'issueThroughput' | 'taskThroughput' | 'token',
): DashboardChartPoint[] {
  return points.map((point) => ({ at: point.at, value: point[metric] }))
}

export function chartRangeLabel(range: DashboardRange): string {
  switch (range) {
    case '24h':
      return '24 小时'
    case '7d':
      return '7 天'
    case '30d':
      return '30 天'
    default:
      return '全部'
  }
}

export function chartTimeLabel(at: string, range: DashboardRange): string {
  const date = new Date(at)
  if (Number.isNaN(date.getTime())) return at
  const pad = (value: number) => String(value).padStart(2, '0')
  if (range === '24h') return `${pad(date.getHours())}:${pad(date.getMinutes())}`
  if (range === 'all') return `${date.getFullYear()}-${pad(date.getMonth() + 1)}`
  return `${pad(date.getMonth() + 1)}-${pad(date.getDate())}`
}

/** In-site link to jump to a pending request's message or target issue. */
export function dashboardPendingPath(item: DashboardPendingRequest): string {
  const link = (item.link ?? '').trim()
  if (link.startsWith('/') && !link.startsWith('//')) return link
  const viaMessage = pendingRequestTarget({
    messageId: item.requestMessageId,
    roomId: item.roomId,
    url: link,
  })
  if (viaMessage) return viaMessage
  if (link.startsWith('http://') || link.startsWith('https://')) return link
  return ''
}

/** Display label for the request target: issue ref/title and/or task ref/title. */
export function pendingTargetLabel(item: DashboardPendingRequest): string {
  const issueRef = item.issueNumber ? `#${item.issueNumber}` : ''
  const issuePart = item.issueTitle
    ? issueRef
      ? `${issueRef} ${item.issueTitle}`
      : item.issueTitle
    : issueRef
  const taskRef = item.taskNumber ? `task #${item.taskNumber}` : ''
  const taskPart = item.taskTitle
    ? taskRef
      ? `${taskRef} ${item.taskTitle}`
      : item.taskTitle
    : taskRef
  return [issuePart, taskPart].filter(Boolean).join(' · ')
}

/** Body summary text (P2b `body`). */
export function pendingSummaryText(item: DashboardPendingRequest): string {
  return (item.body ?? '').trim()
}

export function pendingMultiProject(
  item: Pick<DashboardPendingRequest, 'multiProject' | 'projectIds'>,
): boolean {
  return item.multiProject === true || (item.projectIds?.length ?? 0) > 1
}

export function pendingKindLabel(kind: string | undefined): string {
  return pendingRequestKindLabel(kind)
}

const RANGE_MS: Record<Exclude<DashboardRange, 'all'>, number> = {
  '24h': 24 * 60 * 60 * 1000,
  '7d': 7 * 24 * 60 * 60 * 1000,
  '30d': 30 * 24 * 60 * 60 * 1000,
}

/**
 * Caption for the token curve. Before `tokenDataStart` the chart has no data, so
 * it must not read as a real 0. Returns '' when there is nothing to say.
 * - undefined: old backend did not send the field -> unknown, say nothing.
 * - null: no token records yet.
 * - string: says where recording starts when the selected range begins earlier.
 */
export function tokenDataNote(
  tokenDataStart: string | null | undefined,
  range: DashboardRange,
  now: number,
): string {
  if (tokenDataStart === undefined) return ''
  if (tokenDataStart === null) return 'token 记录尚未开始，暂无数据'
  const start = Date.parse(tokenDataStart)
  if (!Number.isFinite(start)) return ''
  const rangeStart = range === 'all' ? Number.NEGATIVE_INFINITY : now - RANGE_MS[range]
  if (rangeStart >= start) return ''
  return `数据从 ${formatMeetingTime(tokenDataStart, new Date(now))} 开始记录，之前的时间不计入`
}

/** Caption for the task curve when done tasks lack a done time and were left out. */
export function taskDoneMissingNote(count: number | undefined): string {
  if (count === undefined || !Number.isFinite(count) || count <= 0) return ''
  return `${count} 个 task 缺完成时间，未计入曲线`
}
