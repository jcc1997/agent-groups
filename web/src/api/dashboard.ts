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
  uptimeSeconds: number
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
}

/** Pending Final Rollup / Proposal / Handback request, read-only. */
export interface DashboardPendingRequest {
  kind: string
  /** Request message id (the row's stable id). */
  id?: string
  /** #92 P2b canonical request message id. */
  requestMessageId?: string
  title?: string
  summary: string
  authorId?: string
  authorName?: string
  targetType?: string
  targetId?: string
  targetLabel?: string
  issueId?: string
  projectId?: string
  createdAt?: string
  /** Server-formatted wait duration (preferred when present). */
  age?: string
  ageSeconds?: number
  stale?: boolean
  status?: string
  messageId?: string
  roomId?: string
  /** #92 P2b canonical in-site link (e.g. /rooms/{room}?thread={messageId}). */
  link?: string
  url?: string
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
      ) ?? 0,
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
  return { range, granularitySeconds, points }
}

export function normalizeDashboardPendingRequest(
  raw: unknown,
): DashboardPendingRequest | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined
  const record = raw as Record<string, unknown>
  const target = asRecord(pick(record, 'target'))
  const kind = (pickString(record, 'kind', 'requestKind', 'request_kind', 'type') ?? '').trim()
  const issueId = pickString(record, 'issueId', 'issue_id') ?? pickString(target, 'issueId')
  const targetTaskId =
    pickString(record, 'targetTaskId', 'target_task_id', 'taskId', 'task_id') ??
    pickString(target, 'taskId')
  const issueTitle = pickString(record, 'issueTitle', 'issue_title') ?? pickString(target, 'title')
  const taskTitle = pickString(record, 'taskTitle', 'task_title')
  const issueNumber = pickNumber(record, 'issueNumber', 'issue_number')
  const taskNumber = pickNumber(record, 'taskNumber', 'task_number')
  const targetIssueIdsRaw = pick(record, 'targetIssueIds', 'target_issue_ids')
  const targetIssueIds = Array.isArray(targetIssueIdsRaw)
    ? targetIssueIdsRaw.map((value) => String(value)).filter(Boolean)
    : []
  const explicitType = pickString(record, 'targetType', 'target_type') ?? pickString(target, 'type', 'kind')
  const targetType =
    explicitType ??
    (targetTaskId || taskTitle || taskNumber ? 'task' : issueId || issueTitle || issueNumber ? 'issue' : undefined)
  const targetId = targetTaskId ?? issueId ?? pickString(target, 'id') ?? (targetIssueIds.length === 1 ? targetIssueIds[0] : undefined)
  function issueLabel(): string | undefined {
    const issueRef = issueNumber ? `#${issueNumber}` : ''
    if (taskTitle) {
      const taskLabel = taskNumber ? `task #${taskNumber} ${taskTitle}` : taskTitle
      if (issueTitle) return `${issueRef || issueTitle} · ${taskLabel}`
      if (issueRef) return `${issueRef} · ${taskLabel}`
      return taskLabel
    }
    if (issueTitle) return issueRef ? `${issueRef} ${issueTitle}` : issueTitle
    if (issueNumber) return issueRef
    if (taskNumber) return `task #${taskNumber}`
    if (targetIssueIds.length > 1) return `${targetIssueIds.length} 个 issue`
    return undefined
  }
  const targetLabel =
    pickString(record, 'targetLabel', 'target_label') ?? issueLabel() ?? pickString(target, 'label')
  const summary = pickString(record, 'summary', 'body', 'text') ?? ''
  const messageId = pickString(
    record,
    'requestMessageId',
    'request_message_id',
    'messageId',
    'message_id',
    'id',
  )
  return {
    kind: kind || 'request',
    id: messageId,
    requestMessageId: messageId,
    title: pickString(record, 'title', 'subject') ?? targetLabel,
    summary: summary || targetLabel || '',
    authorId: pickString(record, 'authorId', 'author_id'),
    authorName: pickString(record, 'authorName', 'author_name', 'author'),
    targetType,
    targetId,
    targetLabel,
    issueId,
    projectId:
      pickString(record, 'projectId', 'project_id') ?? pickString(target, 'projectId', 'project_id'),
    createdAt: pickString(record, 'createdAt', 'created_at', 'submittedAt', 'submitted_at'),
    age: pickString(record, 'age'),
    ageSeconds: pickNumber(record, 'ageSeconds', 'age_seconds'),
    stale: pickBool(record, 'stale') === true,
    status: pickString(record, 'status'),
    messageId,
    roomId: pickString(record, 'roomId', 'room_id'),
    link: pickString(record, 'link', 'href'),
    url: pickString(record, 'url', 'link', 'href'),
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

export async function getDashboardPending(projectId?: string): Promise<DashboardPendingRequest[]> {
  const data = await api.get<unknown>('/dashboard/pending', { query: projectQuery(projectId) })
  return listOf(data, 'pending', 'requests', 'items', 'data')
    .map(normalizeDashboardPendingRequest)
    .filter((item): item is DashboardPendingRequest => Boolean(item))
}
