import { api } from './client'
import { asRecord, listOf, pick, pickBool, pickNumber, pickString } from './normalize'

/** Time ranges supported by the 3h-bucketed dashboard series. */
export type DashboardRange = '24h' | '7d' | '30d' | 'all'

export const DASHBOARD_RANGES: readonly DashboardRange[] = ['24h', '7d', '30d', 'all']
export const DEFAULT_DASHBOARD_RANGE: DashboardRange = '7d'
export const DASHBOARD_BUCKET_SECONDS = 3 * 60 * 60

export interface AgentStatusCounts {
  working: number
  idle: number
  error: number
  stalled: number
  total?: number
}

export interface DashboardSummary extends AgentStatusCounts {
  /** Optional per-role breakdown for the status tooltip. */
  byRole: Record<string, AgentStatusCounts>
}

export interface DashboardLeader {
  id: string
  name: string
  status: string
  statusRaw?: string
  issueCount: number
  niumaCount: number
  nodeName?: string
  runtime?: string
  model?: string
  tokenTotal: number
  /** Runtime/session seconds; null = unknown (no start record yet, or old backend). */
  uptimeSeconds: number | null
  /** Runtime/session start (RFC3339); null = unknown. */
  since: string | null
  /**
   * Process state: active / sleeping / stopped. null = absent or unknown.
   * sleeping and stopped mean "未运行", not "未知".
   */
  processState: string | null
}

export interface DashboardSeriesPoint {
  at: string
  issueThroughput: number
  taskThroughput: number
  token: number
}

export interface DashboardSeries {
  range: DashboardRange
  granularitySeconds: number
  points: DashboardSeriesPoint[]
  /**
   * First token record time (RFC3339) for the 3h token series.
   * null = no token records yet; undefined = field absent (old backend, unknown).
   */
  tokenDataStart?: string | null
  /** Done tasks not counted in the task curve because they lack a done time; undefined = absent. */
  taskDoneMissing?: number
  /** Data-start / backfill caveat shown under the charts. */
  backfillNote?: string
}

/** One issue/task a pending request points at (a card can point at several). */
export interface DashboardPendingTarget {
  issueId?: string
  issueNumber?: number
  issueTitle?: string
  taskId?: string
  taskNumber?: number
  taskTitle?: string
}

/**
 * Pending Final Rollup / Proposal / Handback request, read-only.
 * Mirrors the #92 P2b `PendingRequest` fields (no invented targetType/targetLabel).
 */
export interface DashboardPendingRequest {
  kind: string
  requestMessageId?: string
  roomId?: string
  title?: string
  body: string
  authorId?: string
  authorName?: string
  targets?: DashboardPendingTarget[]
  issueId?: string
  issueNumber?: number
  issueTitle?: string
  taskId?: string
  taskNumber?: number
  taskTitle?: string
  createdAt?: string
  ageSeconds?: number
  age?: string
  stale?: boolean
  status?: string
  /** Optional additive project fields (unassigned / multi-project final rollups). */
  projectId?: string
  projectIds?: string[]
  multiProject?: boolean
  unassigned?: boolean
  /** Canonical in-site link (e.g. /rooms/{room}?thread={requestMessageId}). */
  link?: string
}

/** Pending list envelope: `total` counts every pending request, `items` only the returned ones. */
export interface DashboardPendingPage {
  items: DashboardPendingRequest[]
  total: number
}

/**
 * String field that distinguishes "explicit null" (null) from "absent" (undefined).
 * Empty strings count as absent.
 */
function nullableStringOf(record: Record<string, unknown>, ...keys: string[]): string | null | undefined {
  for (const key of keys) {
    if (!(key in record)) continue
    const value = record[key]
    if (value === null) return null
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return undefined
}

export function normalizeDashboardRange(value: unknown): DashboardRange {
  const raw = typeof value === 'string' ? value.trim().toLowerCase() : ''
  if (raw === '24h' || raw === '7d' || raw === '30d' || raw === 'all') return raw
  if (raw === '1d' || raw === 'day') return '24h'
  if (raw === '7days' || raw === 'week') return '7d'
  if (raw === '30days' || raw === 'month') return '30d'
  if (raw === '全部' || raw === '全部时间') return 'all'
  return DEFAULT_DASHBOARD_RANGE
}

function countOf(source: unknown, keys: string[]): number {
  const value = pickNumber(source, ...keys)
  return value !== undefined && value >= 0 ? value : 0
}

export function normalizeAgentStatusCounts(raw: unknown): AgentStatusCounts {
  const record = asRecord(raw)
  const nested = asRecord(pick(record, 'counts', 'summary', 'status', 'agents'))
  const source = Object.keys(nested).length ? { ...record, ...nested } : record
  return {
    working: countOf(source, ['working', 'busy', 'workingCount', 'working_count', 'active']),
    idle: countOf(source, ['idle', 'idleCount', 'idle_count']),
    error: countOf(source, ['error', 'errors', 'errorCount', 'error_count', 'errored']),
    stalled: countOf(source, ['stalled', 'stalledCount', 'stalled_count', 'stale']),
    total: pickNumber(source, 'total', 'totalCount', 'total_count'),
  }
}

export function normalizeDashboardSummary(raw: unknown): DashboardSummary {
  const record = asRecord(raw)
  const base = normalizeAgentStatusCounts(record)
  const nested = asRecord(pick(record, 'summary', 'counts'))
  const rolesRaw =
    pick(record, 'byRole', 'by_role', 'roles') ?? pick(nested, 'byRole', 'by_role', 'roles')
  const byRole: Record<string, AgentStatusCounts> = {}
  if (Array.isArray(rolesRaw)) {
    for (const item of rolesRaw) {
      const role = pickString(item, 'role', 'name') ?? ''
      if (role) byRole[role] = normalizeAgentStatusCounts(item)
    }
  } else {
    for (const [role, value] of Object.entries(asRecord(rolesRaw))) {
      byRole[role] = normalizeAgentStatusCounts(value)
    }
  }
  return { ...base, byRole }
}

function tokenTotalOf(record: Record<string, unknown>): number {
  const nested = asRecord(pick(record, 'token', 'tokenUsage', 'token_usage', 'tokens'))
  if (Object.keys(nested).length) {
    const explicit = pickNumber(nested, 'total', 'tokenTotal', 'token_total')
    if (explicit !== undefined) return explicit
    return (
      (pickNumber(nested, 'input', 'inputTokens', 'input_tokens') ?? 0) +
      (pickNumber(nested, 'output', 'outputTokens', 'output_tokens') ?? 0) +
      (pickNumber(nested, 'reasoning', 'reasoningTokens', 'reasoning_tokens') ?? 0)
    )
  }
  return (
    pickNumber(
      record,
      'tokenTotal',
      'token_total',
      'totalTokens',
      'total_tokens',
      'tokens',
      'tokenCount',
      'token_count',
    ) ?? 0
  )
}

export function normalizeDashboardLeader(raw: unknown): DashboardLeader {
  const record = asRecord(raw)
  const id = pickString(record, 'id', 'agentId', 'agent_id', 'leaderId', 'leader_id') ?? ''
  const nodeRaw = pick(record, 'node', 'executionNode', 'execution_node')
  const runtimeRaw = pick(record, 'runtime', 'runtimeInfo', 'runtime_info')
  return {
    id,
    name: pickString(record, 'name', 'agentName', 'agent_name') ?? id,
    status: (pickString(record, 'status', 'state', 'presence') ?? 'unknown').toLowerCase(),
    statusRaw: pickString(record, 'statusRaw', 'status_raw'),
    issueCount:
      pickNumber(
        record,
        'issueCount',
        'issue_count',
        'currentIssueCount',
        'current_issue_count',
        'openIssues',
        'open_issues',
        'issues',
      ) ?? 0,
    niumaCount:
      pickNumber(
        record,
        'niumaCount',
        'niuma_count',
        'niumas',
        'workerCount',
        'worker_count',
        'workers',
      ) ?? 0,
    nodeName: pickString(record, 'nodeName', 'node_name') ?? pickString(nodeRaw, 'name', 'id'),
    runtime:
      pickString(record, 'runtimeName', 'runtime_name', 'runtime') ??
      pickString(runtimeRaw, 'name', 'id'),
    model:
      pickString(record, 'model', 'modelName', 'model_name') ?? pickString(runtimeRaw, 'model'),
    tokenTotal: tokenTotalOf(record),
    // Missing or null uptime means unknown, never 0.
    uptimeSeconds:
      pickNumber(
        record,
        'uptimeSeconds',
        'uptime_seconds',
        'runningSeconds',
        'running_seconds',
        'sessionSeconds',
        'session_seconds',
        'uptime',
      ) ?? null,
    since: nullableStringOf(record, 'since', 'sinceAt', 'since_at') ?? null,
    processState: pickString(record, 'processState', 'process_state')?.toLowerCase() ?? null,
  }
}

function normalizeSeriesPoint(raw: unknown): DashboardSeriesPoint | undefined {
  const record = asRecord(raw)
  const at = pickString(
    record,
    'at',
    'bucket',
    'bucketStart',
    'bucket_start',
    'timestamp',
    'time',
    't',
    'start',
  )
  if (!at) return undefined
  return {
    at,
    issueThroughput:
      pickNumber(record, 'issueThroughput', 'issue_throughput', 'issues', 'issue') ?? 0,
    taskThroughput: pickNumber(record, 'taskThroughput', 'task_throughput', 'tasks', 'task') ?? 0,
    token:
      pickNumber(
        record,
        'token',
        'tokens',
        'tokenUsage',
        'token_usage',
        'tokenConsumption',
        'token_consumption',
      ) ?? 0,
  }
}

function mergeSeriesArrays(record: Record<string, unknown>): DashboardSeriesPoint[] {
  const seriesSource = asRecord(pick(record, 'series'))
  const source = Object.keys(seriesSource).length ? { ...record, ...seriesSource } : record
  const groups: Array<{
    key: keyof Omit<DashboardSeriesPoint, 'at'>
    names: string[]
  }> = [
    { key: 'issueThroughput', names: ['issueThroughput', 'issue_throughput', 'issue', 'issues'] },
    { key: 'taskThroughput', names: ['taskThroughput', 'task_throughput', 'task', 'tasks'] },
    { key: 'token', names: ['token', 'tokens', 'tokenUsage', 'token_usage'] },
  ]
  const byAt = new Map<string, DashboardSeriesPoint>()
  for (const group of groups) {
    const listRaw = pick(source, ...group.names)
    if (!Array.isArray(listRaw)) continue
    for (const item of listRaw) {
      if (Array.isArray(item) && item.length >= 2) {
        const at = String(item[0] ?? '')
        const value = Number(item[1])
        if (!at || !Number.isFinite(value)) continue
        const point = byAt.get(at) ?? { at, issueThroughput: 0, taskThroughput: 0, token: 0 }
        point[group.key] = value
        byAt.set(at, point)
        continue
      }
      const rec = asRecord(item)
      const at = pickString(rec, 'at', 'bucket', 'timestamp', 'time', 't', 'start')
      const value = pickNumber(rec, 'value', 'count', 'total', 'n')
      if (!at || value === undefined) continue
      const point = byAt.get(at) ?? { at, issueThroughput: 0, taskThroughput: 0, token: 0 }
      point[group.key] = value
      byAt.set(at, point)
    }
  }
  return [...byAt.values()]
}

export function normalizeDashboardSeries(
  raw: unknown,
  fallbackRange: DashboardRange = DEFAULT_DASHBOARD_RANGE,
): DashboardSeries {
  const record = Array.isArray(raw) ? { points: raw } : asRecord(raw)
  const range = normalizeDashboardRange(pickString(record, 'range') ?? fallbackRange)
  const granularitySeconds =
    pickNumber(
      record,
      'granularitySeconds',
      'granularity_seconds',
      'bucketSeconds',
      'bucket_seconds',
    ) ?? DASHBOARD_BUCKET_SECONDS
  const rawPoints = pick(record, 'points', 'buckets', 'items')
  const points = Array.isArray(rawPoints)
    ? rawPoints
        .map(normalizeSeriesPoint)
        .filter((point): point is DashboardSeriesPoint => Boolean(point))
    : mergeSeriesArrays(record)
  points.sort((a, b) => a.at.localeCompare(b.at))
  const taskDoneMissingRaw = pickNumber(record, 'taskDoneMissing', 'task_done_missing')
  return {
    range,
    granularitySeconds,
    points,
    tokenDataStart: nullableStringOf(record, 'tokenDataStart', 'token_data_start'),
    taskDoneMissing:
      taskDoneMissingRaw !== undefined && taskDoneMissingRaw >= 0 ? taskDoneMissingRaw : undefined,
    backfillNote: pickString(record, 'backfillNote', 'backfill_note'),
  }
}

function normalizeDashboardPendingTarget(raw: unknown): DashboardPendingTarget | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined
  const record = raw as Record<string, unknown>
  const target: DashboardPendingTarget = {
    issueId: pickString(record, 'issueId', 'issue_id'),
    issueNumber: pickNumber(record, 'issueNumber', 'issue_number'),
    issueTitle: pickString(record, 'issueTitle', 'issue_title'),
    taskId: pickString(record, 'taskId', 'task_id'),
    taskNumber: pickNumber(record, 'taskNumber', 'task_number'),
    taskTitle: pickString(record, 'taskTitle', 'task_title'),
  }
  const empty = Object.values(target).every((value) => value === undefined)
  return empty ? undefined : target
}

export function normalizeDashboardPendingRequest(
  raw: unknown,
): DashboardPendingRequest | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined
  const record = raw as Record<string, unknown>
  const kind = (pickString(record, 'kind', 'requestKind', 'request_kind', 'type') ?? '').trim()
  const requestMessageId = pickString(
    record,
    'requestMessageId',
    'request_message_id',
    'messageId',
    'message_id',
    'id',
  )
  const targetIssueIdsRaw = pick(record, 'targetIssueIds', 'target_issue_ids')
  const targetIssueIds = Array.isArray(targetIssueIdsRaw)
    ? targetIssueIdsRaw.map((value) => String(value)).filter(Boolean)
    : []
  const issueId =
    pickString(record, 'issueId', 'issue_id') ??
    (targetIssueIds.length === 1 ? targetIssueIds[0] : undefined)
  const hasProjectFields =
    'projectId' in record ||
    'project_id' in record ||
    'projectIds' in record ||
    'project_ids' in record
  const rawProjectIds = pick(record, 'projectIds', 'project_ids')
  const projectIds = Array.isArray(rawProjectIds)
    ? rawProjectIds.map((value) => String(value).trim()).filter(Boolean)
    : undefined
  const projectId = pickString(record, 'projectId', 'project_id')
  const explicitUnassigned = pickBool(
    record,
    'unassigned',
    'unassignedProject',
    'unassigned_project',
    'projectUnassigned',
    'project_unassigned',
  )
  const unassigned =
    explicitUnassigned === true
      ? true
      : explicitUnassigned === false
        ? false
        : hasProjectFields && (projectIds?.length ?? 0) === 0 && !projectId
          ? true
          : undefined
  const multiProject =
    pickBool(record, 'multiProject', 'multi_project') === true || (projectIds?.length ?? 0) > 1
  const targetsRaw = pick(record, 'targets')
  const targets = Array.isArray(targetsRaw)
    ? targetsRaw
        .map(normalizeDashboardPendingTarget)
        .filter((item): item is DashboardPendingTarget => Boolean(item))
    : undefined
  return {
    kind: kind || 'request',
    requestMessageId,
    roomId: pickString(record, 'roomId', 'room_id'),
    title: pickString(record, 'title', 'subject'),
    body: pickString(record, 'body', 'summary', 'text') ?? '',
    authorId: pickString(record, 'authorId', 'author_id'),
    authorName: pickString(record, 'authorName', 'author_name', 'author'),
    issueId,
    issueNumber: pickNumber(record, 'issueNumber', 'issue_number'),
    issueTitle: pickString(record, 'issueTitle', 'issue_title'),
    taskId: pickString(record, 'taskId', 'task_id', 'targetTaskId', 'target_task_id'),
    taskNumber: pickNumber(record, 'taskNumber', 'task_number'),
    taskTitle: pickString(record, 'taskTitle', 'task_title'),
    createdAt: pickString(record, 'createdAt', 'created_at', 'submittedAt', 'submitted_at'),
    ageSeconds: pickNumber(record, 'ageSeconds', 'age_seconds'),
    age: pickString(record, 'age'),
    stale: pickBool(record, 'stale') === true,
    status: pickString(record, 'status'),
    projectId,
    ...(projectIds !== undefined ? { projectIds } : {}),
    multiProject,
    ...(unassigned !== undefined ? { unassigned } : {}),
    ...(targets !== undefined ? { targets } : {}),
    link: pickString(record, 'link', 'url', 'href'),
  }
}

function projectQuery(projectId?: string): { projectId?: string } {
  const value = (projectId ?? '').trim()
  return value ? { projectId: value } : {}
}

export async function getDashboardSummary(): Promise<DashboardSummary> {
  return normalizeDashboardSummary(await api.get<unknown>('/dashboard/summary'))
}

export async function getDashboardLeaders(projectId?: string): Promise<DashboardLeader[]> {
  const data = await api.get<unknown>('/dashboard/leaders', { query: projectQuery(projectId) })
  return listOf(data, 'leaders', 'items', 'data')
    .map(normalizeDashboardLeader)
    .filter((leader) => Boolean(leader.id))
}

export async function getDashboardSeries(
  range: DashboardRange,
  projectId?: string,
): Promise<DashboardSeries> {
  const data = await api.get<unknown>('/dashboard/series', {
    query: { range, ...projectQuery(projectId) },
  })
  return normalizeDashboardSeries(data, range)
}

export function normalizeDashboardPendingPage(raw: unknown): DashboardPendingPage {
  const record = asRecord(raw)
  const items = listOf(raw, 'items', 'requests', 'pending', 'data')
    .map(normalizeDashboardPendingRequest)
    .filter((item): item is DashboardPendingRequest => Boolean(item))
  // Without a total the list is taken as complete.
  const total = pickNumber(record, 'total', 'totalCount', 'total_count')
  return { items, total: total !== undefined && total >= items.length ? total : items.length }
}

export async function getDashboardPending(projectId?: string): Promise<DashboardPendingPage> {
  const data = await api.get<unknown>('/dashboard/pending', { query: projectQuery(projectId) })
  return normalizeDashboardPendingPage(data)
}

// ---- Lead time aggregate (#128 T3) ----------------------------------------

/** Time ranges supported by the lead time aggregate (no 24h; backend default is 30d). */
export type LeadTimeRange = '7d' | '30d' | 'all'
export const LEAD_TIME_RANGES: readonly LeadTimeRange[] = ['7d', '30d', 'all']
export const DEFAULT_LEAD_TIME_RANGE: LeadTimeRange = '30d'

export interface LeadTimeBucketPoint {
  at: string
  count: number
  p50Seconds: number | null
  p90Seconds: number | null
  meanSeconds: number | null
}

export interface LeadTimeStat {
  count: number
  p50Seconds: number | null
  p90Seconds: number | null
  meanSeconds: number | null
  maxSeconds: number | null
  buckets: LeadTimeBucketPoint[]
}

export interface LeadTimeStageStat {
  count: number
  p50Seconds: number | null
  p90Seconds: number | null
  meanSeconds: number | null
  missing: number
}

export interface LeadTimeApprovalStat {
  count: number
  p50Seconds: number | null
  p90Seconds: number | null
  meanSeconds: number | null
}

export interface LeadTimePendingApproval {
  kind: string
  requestMessageId: string
  roomId: string
  issueId?: string
  issueNumber?: number
  issueTitle?: string
  taskId?: string
  createdAt: string
  waitSeconds: number
}

export interface LeadTimeSlowItem {
  kind: string
  approvalKind?: string
  issueId?: string
  issueNumber?: number
  issueTitle?: string
  taskId?: string
  seconds: number
  at?: string
}

export interface LeadTimeTaskCycle {
  count: number
  p50Seconds: number | null
  p90Seconds: number | null
  meanSeconds: number | null
  missing: number
}

export interface LeadTimeBasis {
  issuesTotal: number
  acceptedWithClosedAt: number
  missingStages: number
  requestsDecided: number
  tasksTotal: number
  tasksWithDoneAt: number
  notes: string[]
}

export interface LeadTimeMetrics {
  projectId?: string
  range: LeadTimeRange
  bucket: string
  from: string
  to: string
  generatedAt: string
  leadTime: LeadTimeStat
  stages: { queue: LeadTimeStageStat; deliver: LeadTimeStageStat }
  approvals: {
    handback: LeadTimeApprovalStat
    finalRollup: LeadTimeApprovalStat
    proposal: LeadTimeApprovalStat
    pendingTop: LeadTimePendingApproval[]
  }
  taskCycle: LeadTimeTaskCycle
  slowest: LeadTimeSlowItem[]
  basis: LeadTimeBasis
}

export interface LeadTimeQuery {
  projectId?: string
  range?: LeadTimeRange
  bucket?: 'day' | 'week'
  top?: number
}

export function normalizeLeadTimeRange(value: unknown): LeadTimeRange {
  const raw = typeof value === 'string' ? value.trim().toLowerCase() : ''
  if (raw === '7d' || raw === '30d' || raw === 'all') return raw
  if (raw === '7days' || raw === 'week') return '7d'
  if (raw === '30days' || raw === 'month') return '30d'
  if (raw === '全部' || raw === '全部时间') return 'all'
  return DEFAULT_LEAD_TIME_RANGE
}

function nullableNumber(source: unknown, ...keys: string[]): number | null {
  const value = pickNumber(source, ...keys)
  return value === undefined ? null : value
}

function normalizeLeadTimeBucketPoint(raw: unknown): LeadTimeBucketPoint | undefined {
  const record = asRecord(raw)
  const at = pickString(record, 'at', 'bucket', 'bucketStart', 'bucket_start', 'start', 'time', 't')
  if (!at) return undefined
  return {
    at,
    count: countOf(record, ['count', 'n']),
    p50Seconds: nullableNumber(record, 'p50Seconds', 'p50_seconds', 'p50'),
    p90Seconds: nullableNumber(record, 'p90Seconds', 'p90_seconds', 'p90'),
    meanSeconds: nullableNumber(record, 'meanSeconds', 'mean_seconds', 'mean'),
  }
}

export function normalizeLeadTimeStat(raw: unknown): LeadTimeStat {
  const record = asRecord(raw)
  const bucketsRaw = pick(record, 'buckets', 'points', 'items')
  const buckets = Array.isArray(bucketsRaw)
    ? bucketsRaw
        .map(normalizeLeadTimeBucketPoint)
        .filter((point): point is LeadTimeBucketPoint => Boolean(point))
    : []
  buckets.sort((a, b) => a.at.localeCompare(b.at))
  return {
    count: countOf(record, ['count', 'n']),
    p50Seconds: nullableNumber(record, 'p50Seconds', 'p50_seconds', 'p50'),
    p90Seconds: nullableNumber(record, 'p90Seconds', 'p90_seconds', 'p90'),
    meanSeconds: nullableNumber(record, 'meanSeconds', 'mean_seconds', 'mean'),
    maxSeconds: nullableNumber(record, 'maxSeconds', 'max_seconds', 'max'),
    buckets,
  }
}

export function normalizeLeadTimeStageStat(raw: unknown): LeadTimeStageStat {
  const record = asRecord(raw)
  return {
    count: countOf(record, ['count', 'n']),
    p50Seconds: nullableNumber(record, 'p50Seconds', 'p50_seconds', 'p50'),
    p90Seconds: nullableNumber(record, 'p90Seconds', 'p90_seconds', 'p90'),
    meanSeconds: nullableNumber(record, 'meanSeconds', 'mean_seconds', 'mean'),
    missing: countOf(record, ['missing', 'missingCount', 'missing_count']),
  }
}

export function normalizeLeadTimeApprovalStat(raw: unknown): LeadTimeApprovalStat {
  const record = asRecord(raw)
  return {
    count: countOf(record, ['count', 'n']),
    p50Seconds: nullableNumber(record, 'p50Seconds', 'p50_seconds', 'p50'),
    p90Seconds: nullableNumber(record, 'p90Seconds', 'p90_seconds', 'p90'),
    meanSeconds: nullableNumber(record, 'meanSeconds', 'mean_seconds', 'mean'),
  }
}

export function normalizeLeadTimePendingApproval(raw: unknown): LeadTimePendingApproval | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined
  const record = raw as Record<string, unknown>
  const kind = (pickString(record, 'kind', 'requestKind', 'request_kind') ?? '').trim() || 'request'
  return {
    kind,
    requestMessageId:
      pickString(record, 'requestMessageId', 'request_message_id', 'messageId', 'message_id') ?? '',
    roomId: pickString(record, 'roomId', 'room_id') ?? '',
    issueId: pickString(record, 'issueId', 'issue_id'),
    issueNumber: pickNumber(record, 'issueNumber', 'issue_number'),
    issueTitle: pickString(record, 'issueTitle', 'issue_title'),
    taskId: pickString(record, 'taskId', 'task_id'),
    createdAt: pickString(record, 'createdAt', 'created_at') ?? '',
    waitSeconds: countOf(record, ['waitSeconds', 'wait_seconds', 'wait']),
  }
}

export function normalizeLeadTimeSlowItem(raw: unknown): LeadTimeSlowItem | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined
  const record = raw as Record<string, unknown>
  const kind = (pickString(record, 'kind', 'type') ?? '').trim()
  if (!kind) return undefined
  return {
    kind,
    approvalKind: pickString(record, 'approvalKind', 'approval_kind'),
    issueId: pickString(record, 'issueId', 'issue_id'),
    issueNumber: pickNumber(record, 'issueNumber', 'issue_number'),
    issueTitle: pickString(record, 'issueTitle', 'issue_title'),
    taskId: pickString(record, 'taskId', 'task_id'),
    seconds: countOf(record, ['seconds', 'durationSeconds', 'duration_seconds']),
    at: pickString(record, 'at', 'time'),
  }
}

export function normalizeLeadTimeBasis(raw: unknown): LeadTimeBasis {
  const record = asRecord(raw)
  const notesRaw = pick(record, 'notes')
  const notes = Array.isArray(notesRaw) ? notesRaw.map((note) => String(note)).filter(Boolean) : []
  return {
    issuesTotal: countOf(record, ['issuesTotal', 'issues_total']),
    acceptedWithClosedAt: countOf(record, ['acceptedWithClosedAt', 'accepted_with_closed_at']),
    missingStages: countOf(record, ['missingStages', 'missing_stages']),
    requestsDecided: countOf(record, ['requestsDecided', 'requests_decided']),
    tasksTotal: countOf(record, ['tasksTotal', 'tasks_total']),
    tasksWithDoneAt: countOf(record, ['tasksWithDoneAt', 'tasks_with_done_at']),
    notes,
  }
}

export function normalizeLeadTimeMetrics(
  raw: unknown,
  fallbackRange: LeadTimeRange = DEFAULT_LEAD_TIME_RANGE,
): LeadTimeMetrics {
  const record = asRecord(raw)
  const stagesRec = asRecord(pick(record, 'stages'))
  const approvalsRec = asRecord(pick(record, 'approvals'))
  const pendingRaw = pick(approvalsRec, 'pendingTop', 'pending_top', 'pending')
  const pendingTop = Array.isArray(pendingRaw)
    ? pendingRaw
        .map(normalizeLeadTimePendingApproval)
        .filter((item): item is LeadTimePendingApproval => Boolean(item))
    : []
  const slowestRaw = pick(record, 'slowest', 'slowestItems', 'slowest_items')
  const slowest = Array.isArray(slowestRaw)
    ? slowestRaw
        .map(normalizeLeadTimeSlowItem)
        .filter((item): item is LeadTimeSlowItem => Boolean(item))
    : []
  const taskRec = asRecord(pick(record, 'taskCycle', 'task_cycle'))
  return {
    projectId: pickString(record, 'projectId', 'project_id'),
    range: normalizeLeadTimeRange(pickString(record, 'range') ?? fallbackRange),
    bucket: (pickString(record, 'bucket', 'granularity') ?? 'day').toLowerCase(),
    from: pickString(record, 'from', 'fromAt', 'from_at') ?? '',
    to: pickString(record, 'to', 'toAt', 'to_at') ?? '',
    generatedAt: pickString(record, 'generatedAt', 'generated_at') ?? '',
    leadTime: normalizeLeadTimeStat(pick(record, 'leadTime', 'lead_time')),
    stages: {
      queue: normalizeLeadTimeStageStat(pick(stagesRec, 'queue')),
      deliver: normalizeLeadTimeStageStat(pick(stagesRec, 'deliver')),
    },
    approvals: {
      handback: normalizeLeadTimeApprovalStat(pick(approvalsRec, 'handback')),
      finalRollup: normalizeLeadTimeApprovalStat(pick(approvalsRec, 'finalRollup', 'final_rollup')),
      proposal: normalizeLeadTimeApprovalStat(pick(approvalsRec, 'proposal')),
      pendingTop,
    },
    taskCycle: {
      count: countOf(taskRec, ['count', 'n']),
      p50Seconds: nullableNumber(taskRec, 'p50Seconds', 'p50_seconds', 'p50'),
      p90Seconds: nullableNumber(taskRec, 'p90Seconds', 'p90_seconds', 'p90'),
      meanSeconds: nullableNumber(taskRec, 'meanSeconds', 'mean_seconds', 'mean'),
      missing: countOf(taskRec, ['missing', 'missingCount', 'missing_count']),
    },
    slowest,
    basis: normalizeLeadTimeBasis(pick(record, 'basis')),
  }
}

/** GET /api/v1/metrics/lead-time (read-only; backend defaults range=30d, bucket=day, top=5). */
export async function fetchLeadTime(query: LeadTimeQuery = {}): Promise<LeadTimeMetrics> {
  const range = query.range ?? DEFAULT_LEAD_TIME_RANGE
  const params: Record<string, string | number> = { range }
  const project = (query.projectId ?? '').trim()
  if (project) params.projectId = project
  if (query.bucket) params.bucket = query.bucket
  if (query.top !== undefined) params.top = query.top
  const data = await api.get<unknown>('/metrics/lead-time', { query: params })
  return normalizeLeadTimeMetrics(data, range)
}
