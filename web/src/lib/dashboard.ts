import type {
  DashboardLeader,
  DashboardPendingRequest,
  DashboardPendingTarget,
  DashboardRange,
  DashboardSeriesPoint,
  LeadTimeBasis,
} from '../api/dashboard'
import { formatMeetingTime } from './format'
import { pendingRequestKindLabel, pendingRequestTarget } from './issueDetail'

/** `value: null` is a gap: no data for that bucket, drawn as nothing (never as 0). */
export interface DashboardChartPoint {
  at: string
  value: number | null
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
export const UPTIME_STOPPED_LABEL = '未运行'
export const UPTIME_STOPPED_HINT = '当前没有运行中的进程'

/** sleeping / stopped processes are not running: that is "未运行", not "未知". */
export function leaderIsNotRunning(leader: Pick<DashboardLeader, 'processState'>): boolean {
  const state = (leader.processState ?? '').trim().toLowerCase()
  return state === 'sleeping' || state === 'stopped'
}

/** Runtime column copy for one Leader row. */
export function leaderUptimeLabel(
  leader: Pick<DashboardLeader, 'processState' | 'uptimeSeconds'>,
): string {
  if (leaderIsNotRunning(leader)) return UPTIME_STOPPED_LABEL
  return formatUptime(leader.uptimeSeconds)
}

/** Tooltip for the runtime column; explains "未运行" and "未知" differently. */
export function leaderUptimeHint(
  leader: Pick<DashboardLeader, 'processState' | 'uptimeSeconds'>,
): string {
  if (leaderIsNotRunning(leader)) return UPTIME_STOPPED_HINT
  if (leader.uptimeSeconds == null) return UPTIME_UNKNOWN_HINT
  return `${leader.uptimeSeconds} 秒`
}

/** True only for a row whose runtime is genuinely unknown (not merely stopped). */
export function leaderUptimeUnknown(
  leader: Pick<DashboardLeader, 'processState' | 'uptimeSeconds'>,
): boolean {
  return !leaderIsNotRunning(leader) && leader.uptimeSeconds == null
}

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

/** Targets of a request: the explicit list, else the single issue/task fields. */
function pendingTargetsOf(item: DashboardPendingRequest): DashboardPendingTarget[] {
  if (item.targets?.length) return item.targets
  const single: DashboardPendingTarget = {
    issueId: item.issueId,
    issueNumber: item.issueNumber,
    issueTitle: item.issueTitle,
    taskId: item.taskId,
    taskNumber: item.taskNumber,
    taskTitle: item.taskTitle,
  }
  const hasAny = Object.values(single).some((value) => value !== undefined && value !== '')
  return hasAny ? [single] : []
}

function issuePart(target: DashboardPendingTarget): string {
  const ref = target.issueNumber ? `#${target.issueNumber}` : ''
  if (!target.issueTitle) return ref
  return ref ? `${ref} ${target.issueTitle}` : target.issueTitle
}

function taskPart(target: DashboardPendingTarget): string {
  const ref = target.taskNumber ? `task #${target.taskNumber}` : ''
  if (!target.taskTitle) return ref
  return ref ? `${ref} ${target.taskTitle}` : target.taskTitle
}

/** Full label for the request target(s): every issue and task, with titles. Used as tooltip. */
export function pendingTargetLabel(item: DashboardPendingRequest): string {
  const targets = pendingTargetsOf(item)
  const issues = unique(targets.map(issuePart).filter(Boolean))
  const tasks = unique(targets.map(taskPart).filter(Boolean))
  return [...issues, ...tasks].join(' · ')
}

/**
 * Short label shown on the card. A single issue keeps its title; several issues
 * list every number (so none is hidden) and drop titles, which go in the tooltip.
 */
export function pendingTargetDisplay(item: DashboardPendingRequest): string {
  const targets = pendingTargetsOf(item)
  const issueNumbers = unique(
    targets.map((target) => (target.issueNumber ? `#${target.issueNumber}` : '')).filter(Boolean),
  )
  const issues =
    issueNumbers.length > 1
      ? [issueNumbers.join(' ')]
      : unique(targets.map(issuePart).filter(Boolean))
  const tasks = unique(targets.map(taskPart).filter(Boolean))
  return [...issues, ...tasks].join(' · ')
}

function unique(values: string[]): string[] {
  return [...new Set(values)]
}

/**
 * "共 N 条，显示最早的 M 条" when the backend returned fewer rows than it has.
 * Returns '' when everything is shown.
 */
export function pendingTotalNote(shown: number, total: number): string {
  if (!Number.isFinite(total) || total <= shown) return ''
  return `共 ${total} 条，显示最早的 ${shown} 条`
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
  if (tokenDataStart === null) return '从第一次产生用量起开始记录'
  const start = Date.parse(tokenDataStart)
  if (!Number.isFinite(start)) return ''
  const rangeStart = range === 'all' ? Number.NEGATIVE_INFINITY : now - RANGE_MS[range]
  if (rangeStart >= start) return ''
  return `数据从 ${formatMeetingTime(tokenDataStart, new Date(now))} 开始记录，之前的时间不计入`
}

/**
 * Token curve before its data start is a gap, not a 0. The line starts at the
 * bucket that contains the start (the last bucket beginning at or before it).
 * - undefined: old backend, field absent -> points unchanged.
 * - null: recording has not started -> every point is a gap.
 * The axis keeps every point the backend returned, so the selected range stays visible.
 */
export function maskBeforeDataStart(
  points: readonly DashboardChartPoint[],
  tokenDataStart: string | null | undefined,
): DashboardChartPoint[] {
  if (tokenDataStart === undefined) return [...points]
  if (tokenDataStart === null) return points.map((point) => ({ at: point.at, value: null }))
  const start = Date.parse(tokenDataStart)
  if (!Number.isFinite(start)) return [...points]
  let firstDrawn = -1
  points.forEach((point, index) => {
    const at = Date.parse(point.at)
    if (Number.isFinite(at) && at <= start) firstDrawn = index
  })
  if (firstDrawn <= 0) return [...points]
  return points.map((point, index) =>
    index < firstDrawn ? { at: point.at, value: null } : point,
  )
}

/** Caption for the task curve when done tasks lack a done time and were left out. */
export function taskDoneMissingNote(count: number | undefined): string {
  if (count === undefined || !Number.isFinite(count) || count <= 0) return ''
  return `${count} 个 task 缺完成时间，未计入曲线`
}

/** Lead time / wait seconds -> compact human duration. null/undefined = '—' (no sample). */
export function formatLeadSeconds(seconds: number | null | undefined): string {
  if (seconds === null || seconds === undefined || !Number.isFinite(seconds)) return '—'
  const value = Math.max(0, Math.round(seconds))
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

const LEAD_TIME_SLOW_KIND_LABELS: Record<string, string> = {
  leadtime: 'Lead time',
  lead_time: 'Lead time',
  approval: '审批等待',
  taskcycle: 'Task 周期',
  task_cycle: 'Task 周期',
}

export function leadTimeSlowKindLabel(kind: string | undefined): string {
  const raw = (kind ?? '').trim()
  if (!raw) return '等待项'
  return LEAD_TIME_SLOW_KIND_LABELS[raw.toLowerCase()] ?? raw
}

/** Small muted coverage line for the lead time basis counts. */
export function leadTimeBasisNote(basis: LeadTimeBasis): string {
  const parts = [
    `accepted 样本 ${basis.acceptedWithClosedAt}/${basis.issuesTotal}`,
    `已裁决审批 ${basis.requestsDecided}`,
    `task 周期 ${basis.tasksWithDoneAt}/${basis.tasksTotal}`,
  ]
  if (basis.missingStages > 0) parts.push(`缺审计 ${basis.missingStages}`)
  return parts.join(' · ')
}
