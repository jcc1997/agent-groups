import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  fetchLeadTime,
  getDashboardLeaders,
  getDashboardPending,
  getDashboardSeries,
  getDashboardSummary,
  normalizeDashboardLeader,
  normalizeDashboardPendingPage,
  normalizeDashboardPendingRequest,
  normalizeDashboardRange,
  normalizeDashboardSeries,
  normalizeDashboardSummary,
  normalizeLeadTimeMetrics,
  normalizeLeadTimeRange,
} from '../../src/api/dashboard'

function jsonResponse(status: number, payload: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(payload),
  } as unknown as Response
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('dashboard normalizers', () => {
  it('normalizes the global status counts and optional role breakdown', () => {
    const summary = normalizeDashboardSummary({
      counts: { working: 2, idle: 3, error: 1, stalled: 0 },
      by_role: { leader: { working: 1, idle: 2 }, niuma: { working: 1 } },
    })
    expect(summary).toMatchObject({ working: 2, idle: 3, error: 1, stalled: 0 })
    expect(summary.byRole.leader).toMatchObject({ working: 1, idle: 2 })
    expect(summary.byRole.niuma?.working).toBe(1)

    const snake = normalizeDashboardSummary({ working_count: 4, idle_count: 5, error_count: 1, stalled_count: 2 })
    expect(snake).toMatchObject({ working: 4, idle: 5, error: 1, stalled: 2 })
  })

  it('normalizes a leader row with nested node/runtime and token usage', () => {
    const leader = normalizeDashboardLeader({
      agent_id: 'leader-1',
      agent_name: '小王',
      status: 'busy',
      issue_count: 3,
      niuma_count: 2,
      node: { name: 'work-mac' },
      runtime: { name: 'codex' },
      model: 'gpt-5',
      token_usage: { input: 1000, output: 500, reasoning: 200 },
      uptime_seconds: 5400,
    })
    expect(leader).toMatchObject({
      id: 'leader-1',
      name: '小王',
      status: 'busy',
      issueCount: 3,
      niumaCount: 2,
      nodeName: 'work-mac',
      runtime: 'codex',
      model: 'gpt-5',
      tokenTotal: 1700,
      uptimeSeconds: 5400,
    })
  })

  it('keeps uptime and since unknown (null) when the backend has no start record or is an old backend', () => {
    const noRecord = normalizeDashboardLeader({ id: 'leader-1', uptimeSeconds: null, since: null })
    expect(noRecord.uptimeSeconds).toBeNull()
    expect(noRecord.since).toBeNull()

    const oldBackend = normalizeDashboardLeader({ id: 'leader-2', name: '小李' })
    expect(oldBackend.uptimeSeconds).toBeNull()
    expect(oldBackend.since).toBeNull()

    const started = normalizeDashboardLeader({
      id: 'leader-3',
      uptimeSeconds: 0,
      since: '2026-12-31T08:00:00Z',
    })
    expect(started.uptimeSeconds).toBe(0)
    expect(started.since).toBe('2026-12-31T08:00:00Z')
  })

  it('reads tokenDataStart (null vs absent) and taskDoneMissing from the series response', () => {
    const withStart = normalizeDashboardSeries({
      range: '7d',
      tokenDataStart: '2026-12-29T00:00:00Z',
      taskDoneMissing: 2,
      points: [],
    })
    expect(withStart.tokenDataStart).toBe('2026-12-29T00:00:00Z')
    expect(withStart.taskDoneMissing).toBe(2)

    const noRecord = normalizeDashboardSeries({ range: '7d', tokenDataStart: null, points: [] })
    expect(noRecord.tokenDataStart).toBeNull()
    expect(noRecord.taskDoneMissing).toBeUndefined()

    // Old backend: neither field present -> unknown, and it still normalizes without throwing.
    const oldBackend = normalizeDashboardSeries({ range: '7d', points: [] })
    expect(oldBackend.tokenDataStart).toBeUndefined()
    expect(oldBackend.taskDoneMissing).toBeUndefined()
    expect(oldBackend.points).toEqual([])
  })

  it('normalizes series points and merges separate per-metric series arrays', () => {
    const points = normalizeDashboardSeries({
      range: '24h',
      backfill_note: 'Token 事件自 2026-12-29 起',
      points: [
        { at: '2026-12-31T03:00:00Z', issue_throughput: 1, task_throughput: 2, token: 300 },
      ],
    })
    expect(points.range).toBe('24h')
    expect(points.backfillNote).toBe('Token 事件自 2026-12-29 起')
    expect(points.points).toEqual([
      { at: '2026-12-31T03:00:00Z', issueThroughput: 1, taskThroughput: 2, token: 300 },
    ])

    const merged = normalizeDashboardSeries(
      {
        issue_throughput: [{ at: '2026-12-31T03:00:00Z', count: 2 }],
        task_throughput: [{ at: '2026-12-31T03:00:00Z', count: 4 }],
        token: [{ at: '2026-12-31T03:00:00Z', value: 900 }],
      },
      '7d',
    )
    expect(merged.points).toEqual([
      { at: '2026-12-31T03:00:00Z', issueThroughput: 2, taskThroughput: 4, token: 900 },
    ])
  })

  it('normalizes #92 P2b pending requests (requestMessageId/body/issue/task/age/link)', () => {
    const pending = normalizeDashboardPendingRequest({
      request_message_id: 'msg-1',
      room_id: 'room-1',
      kind: 'final_rollup',
      title: '请求验收',
      body: '请验收 #100',
      author_name: '小王',
      issue_id: 'iss-1',
      issue_number: 100,
      issue_title: 'UI feedback',
      created_at: '2026-12-31T07:00:00Z',
      age_seconds: 3600,
      age: '1 小时',
      stale: false,
      status: 'pending',
      link: '/rooms/room-1?thread=msg-1',
    })
    expect(pending).toMatchObject({
      requestMessageId: 'msg-1',
      roomId: 'room-1',
      kind: 'final_rollup',
      title: '请求验收',
      body: '请验收 #100',
      authorName: '小王',
      issueId: 'iss-1',
      issueNumber: 100,
      issueTitle: 'UI feedback',
      ageSeconds: 3600,
      age: '1 小时',
      stale: false,
      status: 'pending',
      link: '/rooms/room-1?thread=msg-1',
    })
  })

  it('normalizes ranges', () => {
    expect(normalizeDashboardRange('24h')).toBe('24h')
    expect(normalizeDashboardRange('7days')).toBe('7d')
    expect(normalizeDashboardRange('全部')).toBe('all')
    expect(normalizeDashboardRange('nonsense')).toBe('7d')
  })

  it('matches the T1 backend shape (byRole array, token object, pending requests)', () => {
    const summary = normalizeDashboardSummary({
      working: 1,
      idle: 2,
      error: 0,
      stalled: 0,
      total: 3,
      byRole: [{ role: 'leader', working: 1, idle: 0, error: 0, stalled: 0, total: 1 }],
    })
    expect(summary.byRole.leader?.working).toBe(1)

    const leader = normalizeDashboardLeader({
      id: 'leader-1',
      name: '小王',
      status: 'idle',
      currentIssueCount: 2,
      niumaCount: 1,
      nodeName: 'work-mac',
      runtime: 'codex',
      model: 'gpt-5',
      token: { input: 10, output: 20, reasoning: 5, total: 35 },
      uptimeSeconds: 60,
      since: '2026-12-31T05:00:00Z',
    })
    expect(leader).toMatchObject({
      issueCount: 2,
      tokenTotal: 35,
      uptimeSeconds: 60,
      since: '2026-12-31T05:00:00Z',
    })

    const pending = normalizeDashboardPendingRequest({
      kind: 'final_rollup',
      requestMessageId: 'msg-9',
      roomId: 'room-2',
      title: '验收',
      body: '请验收',
      authorName: '小王',
      issueId: 'iss-1',
      issueNumber: 100,
      issueTitle: 'UI feedback',
      createdAt: '2026-12-31T06:00:00Z',
      age: '2 小时',
      stale: true,
      link: '/rooms/room-2?thread=msg-9',
    })
    expect(pending).toMatchObject({
      requestMessageId: 'msg-9',
      roomId: 'room-2',
      title: '验收',
      body: '请验收',
      issueId: 'iss-1',
      issueNumber: 100,
      issueTitle: 'UI feedback',
      age: '2 小时',
      stale: true,
      link: '/rooms/room-2?thread=msg-9',
    })

    const handback = normalizeDashboardPendingRequest({
      kind: 'handback',
      requestMessageId: 'msg-10',
      issueId: 'iss-1',
      issueNumber: 100,
      issueTitle: 'UI feedback',
      taskId: 'task-1',
      taskNumber: 3,
      taskTitle: '修 bug',
      status: 'pending',
    })
    expect(handback).toMatchObject({
      issueId: 'iss-1',
      taskId: 'task-1',
      taskNumber: 3,
      taskTitle: '修 bug',
      status: 'pending',
    })

    // T1's own contract uses id/summary/targetIssueIds/targetTaskId:
    // tolerate those aliases while keeping the canonical P2b view model.
    const t1Pending = normalizeDashboardPendingRequest({
      kind: 'final_rollup',
      id: 'msg-11',
      roomId: 'room-3',
      title: 'T1 验收',
      summary: 'T1 摘要',
      authorName: '小王',
      targetIssueIds: ['iss-9'],
      targetTaskId: 'task-9',
      issueNumber: 100,
      issueTitle: 'UI',
      taskNumber: 2,
      taskTitle: '修 bug',
      projectId: 'proj-1',
      createdAt: '2026-12-31T06:30:00Z',
      ageSeconds: 7200,
      age: '2 小时',
      stale: true,
      url: '/rooms/room-3?thread=msg-11',
      link: '/rooms/room-3?thread=msg-11',
      projectIds: ['proj-1'],
    })
    expect(t1Pending).toMatchObject({
      requestMessageId: 'msg-11',
      roomId: 'room-3',
      title: 'T1 验收',
      body: 'T1 摘要',
      issueId: 'iss-9',
      issueNumber: 100,
      issueTitle: 'UI',
      taskId: 'task-9',
      taskNumber: 2,
      taskTitle: '修 bug',
      age: '2 小时',
      stale: true,
      link: '/rooms/room-3?thread=msg-11',
      projectIds: ['proj-1'],
      multiProject: false,
    })

    const multi = normalizeDashboardPendingRequest({
      kind: 'final_rollup',
      requestMessageId: 'msg-12',
      projectIds: ['proj-1', 'proj-2'],
      multiProject: true,
    })
    expect(multi?.multiProject).toBe(true)

    const unassigned = normalizeDashboardPendingRequest({
      kind: 'proposal',
      requestMessageId: 'msg-13',
      projectIds: [],
    })
    expect(unassigned?.unassigned).toBe(true)

    const assigned = normalizeDashboardPendingRequest({
      kind: 'proposal',
      requestMessageId: 'msg-14',
      projectId: 'proj-1',
    })
    expect(assigned?.unassigned).toBeUndefined()
  })
})

describe('dashboard API calls', () => {
  it('unwraps summary, leader list and pending list envelopes', async () => {
    const fetchMock = vi.fn(async (url: string) => {
      if (url === '/api/v1/dashboard/summary') {
        return jsonResponse(200, { ok: true, data: { working: 1, idle: 2, error: 0, stalled: 0 } })
      }
      if (url.startsWith('/api/v1/dashboard/leaders')) {
        return jsonResponse(200, { ok: true, data: { leaders: [{ id: 'leader-1', name: 'L1' }] } })
      }
      if (url.startsWith('/api/v1/dashboard/pending')) {
        return jsonResponse(200, { ok: true, data: { pending: [{ kind: 'handback', body: 'x' }] } })
      }
      return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND' } })
    })
    vi.stubGlobal('fetch', fetchMock)

    const summary = await getDashboardSummary()
    expect(summary.working).toBe(1)
    const leaders = await getDashboardLeaders('proj-1')
    expect(leaders).toHaveLength(1)
    expect(leaders[0]?.id).toBe('leader-1')
    const pending = await getDashboardPending('proj-1')
    expect(pending.items[0]?.kind).toBe('handback')
    expect(pending.total).toBe(1)

    const urls = fetchMock.mock.calls.map((call) => call[0] as string)
    expect(urls).toContain('/api/v1/dashboard/leaders?projectId=proj-1')
    expect(urls).toContain('/api/v1/dashboard/pending?projectId=proj-1')
  })

  it('passes range and projectId to the series endpoint and falls back to the requested range', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, { ok: true, data: { range: '30d', points: [] } }),
    )
    vi.stubGlobal('fetch', fetchMock)

    const result = await getDashboardSeries('30d', 'proj-2')
    expect(result.range).toBe('30d')
    const [url] = fetchMock.mock.calls[0] as unknown as [string]
    expect(url).toBe('/api/v1/dashboard/series?range=30d&projectId=proj-2')
  })
})

describe('dashboard #229 normalizers', () => {
  it('reads processState (lowercased) and leaves it null when absent', () => {
    expect(normalizeDashboardLeader({ id: 'l1', processState: 'Sleeping' }).processState).toBe('sleeping')
    expect(normalizeDashboardLeader({ id: 'l1', process_state: 'stopped' }).processState).toBe('stopped')
    expect(normalizeDashboardLeader({ id: 'l1' }).processState).toBeNull()
  })

  it('reads the pending envelope: total from the outer object, items or requests as the list', () => {
    const fromItems = normalizeDashboardPendingPage({
      total: 9,
      items: [{ kind: 'handback', requestMessageId: 'm1', body: 'x' }],
    })
    expect(fromItems.total).toBe(9)
    expect(fromItems.items).toHaveLength(1)

    const fromRequests = normalizeDashboardPendingPage({
      requests: [{ kind: 'proposal', body: 'y' }],
    })
    expect(fromRequests.items).toHaveLength(1)
    // Without a total the list counts as complete.
    expect(fromRequests.total).toBe(1)
  })

  it('reads multiProject, projectIds and targets on a pending request', () => {
    const item = normalizeDashboardPendingRequest({
      kind: 'final_rollup',
      body: 'b',
      multiProject: true,
      projectIds: ['p1', 'p2'],
      targets: [
        { issueId: 'i1', issueNumber: 100, issueTitle: 'UI' },
        { issueId: 'i2', issueNumber: 101 },
        {},
      ],
    })
    expect(item?.multiProject).toBe(true)
    expect(item?.projectIds).toEqual(['p1', 'p2'])
    // The empty target object is dropped.
    expect(item?.targets).toEqual([
      { issueId: 'i1', issueNumber: 100, issueTitle: 'UI' },
      { issueId: 'i2', issueNumber: 101 },
    ])
  })
})

describe('lead time metrics (#128 T3)', () => {
  it('normalizes the T1 backend shape (camelCase) and tolerates snake_case/missing fields', () => {
    const metrics = normalizeLeadTimeMetrics({
      projectId: 'p1',
      range: '30d',
      bucket: 'day',
      from: '2026-12-01T12:00:00Z',
      to: '2026-12-31T12:00:00Z',
      generatedAt: '2026-12-31T12:00:00Z',
      leadTime: {
        count: 3,
        p50Seconds: 3600,
        p90Seconds: 7200,
        meanSeconds: 4200,
        maxSeconds: 7200,
        buckets: [
          { at: '2026-12-31T00:00:00Z', count: 1, p50Seconds: 3600, p90Seconds: 3600, meanSeconds: 3600 },
          { at: '2026-12-30T00:00:00Z', count: 0 },
        ],
      },
      stages: {
        queue: { count: 2, p50Seconds: 600, p90Seconds: 1200, meanSeconds: 900, missing: 1 },
        deliver: { count: 2, p50Seconds: 3000, p90Seconds: 6000, meanSeconds: 4500, missing: 1 },
      },
      approvals: {
        handback: { count: 1, p50Seconds: 120, p90Seconds: 120, meanSeconds: 120 },
        finalRollup: { count: 2, p50Seconds: 240, p90Seconds: 480, meanSeconds: 360 },
        proposal: { count: 0 },
        pendingTop: [
          {
            kind: 'handback',
            requestMessageId: 'm1',
            roomId: 'r1',
            issueId: 'i1',
            issueNumber: 7,
            issueTitle: 'T',
            taskId: 't1',
            createdAt: '2026-12-30T00:00:00Z',
            waitSeconds: 129600,
          },
        ],
      },
      taskCycle: { count: 2, p50Seconds: 1800, p90Seconds: 3600, meanSeconds: 2700, missing: 1 },
      slowest: [
        { kind: 'taskCycle', issueId: 'i1', issueNumber: 7, issueTitle: 'T', taskId: 't1', seconds: 7200, at: '2026-12-30T00:00:00Z' },
        { kind: 'approval', approvalKind: 'final_rollup', issueId: 'i1', seconds: 4800, at: '2026-12-29T00:00:00Z' },
      ],
      basis: { issuesTotal: 5, acceptedWithClosedAt: 3, missingStages: 2, requestsDecided: 3, tasksTotal: 4, tasksWithDoneAt: 2, notes: ['n1'] },
    })
    expect(metrics.range).toBe('30d')
    expect(metrics.leadTime).toMatchObject({
      count: 3,
      p50Seconds: 3600,
      p90Seconds: 7200,
      meanSeconds: 4200,
      maxSeconds: 7200,
    })
    // Buckets are sorted oldest first; missing percentiles become null.
    expect(metrics.leadTime.buckets.map((b) => b.at)).toEqual([
      '2026-12-30T00:00:00Z',
      '2026-12-31T00:00:00Z',
    ])
    expect(metrics.leadTime.buckets[0]).toEqual({
      at: '2026-12-30T00:00:00Z',
      count: 0,
      p50Seconds: null,
      p90Seconds: null,
      meanSeconds: null,
    })
    expect(metrics.stages.queue).toMatchObject({ count: 2, p50Seconds: 600, missing: 1 })
    expect(metrics.approvals.finalRollup).toMatchObject({ count: 2, p50Seconds: 240 })
    expect(metrics.approvals.pendingTop[0]).toMatchObject({
      kind: 'handback',
      requestMessageId: 'm1',
      issueNumber: 7,
      taskId: 't1',
      waitSeconds: 129600,
    })
    expect(metrics.taskCycle).toMatchObject({ count: 2, p50Seconds: 1800, missing: 1 })
    expect(metrics.slowest[0]).toMatchObject({ kind: 'taskCycle', seconds: 7200 })
    expect(metrics.slowest[1]).toMatchObject({ kind: 'approval', approvalKind: 'final_rollup', seconds: 4800 })
    expect(metrics.basis).toMatchObject({
      issuesTotal: 5,
      acceptedWithClosedAt: 3,
      missingStages: 2,
      requestsDecided: 3,
      tasksTotal: 4,
      tasksWithDoneAt: 2,
    })
    expect(metrics.basis.notes).toEqual(['n1'])

    // snake_case + missing fields normalize without throwing.
    const snake = normalizeLeadTimeMetrics({
      range: '7d',
      lead_time: { count: 1, p50_seconds: 10, buckets: [{ at: '2026-12-31T00:00:00Z', count: 1, p50_seconds: 10 }] },
      stages: { queue: { count: 1, p50_seconds: 5, missing_count: 2 } },
      approvals: { final_rollup: { count: 1, p90_seconds: 99 }, pending_top: [{ request_message_id: 'm9', kind: 'handback', wait_seconds: 30 }] },
      task_cycle: { count: 1, p50_seconds: 20 },
    })
    expect(snake.range).toBe('7d')
    expect(snake.leadTime.p50Seconds).toBe(10)
    expect(snake.leadTime.buckets).toHaveLength(1)
    expect(snake.stages.queue.missing).toBe(2)
    expect(snake.approvals.finalRollup.p90Seconds).toBe(99)
    expect(snake.approvals.pendingTop[0]?.requestMessageId).toBe('m9')
    expect(snake.approvals.pendingTop[0]?.waitSeconds).toBe(30)
    expect(snake.taskCycle.p50Seconds).toBe(20)
    expect(snake.slowest).toEqual([])
    expect(snake.leadTime.buckets[0]?.p90Seconds).toBeNull()
  })

  it('normalizes lead time ranges (no 24h; default 30d)', () => {
    expect(normalizeLeadTimeRange('7d')).toBe('7d')
    expect(normalizeLeadTimeRange('30d')).toBe('30d')
    expect(normalizeLeadTimeRange('all')).toBe('all')
    expect(normalizeLeadTimeRange('全部')).toBe('all')
    expect(normalizeLeadTimeRange('24h')).toBe('30d')
    expect(normalizeLeadTimeRange(undefined)).toBe('30d')
  })

  it('calls GET /api/v1/metrics/lead-time with range, projectId, bucket and top', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, { ok: true, data: { range: '7d', leadTime: { count: 0 } } }),
    )
    vi.stubGlobal('fetch', fetchMock)

    const result = await fetchLeadTime({ range: '7d', projectId: 'proj-2', bucket: 'week', top: 3 })
    expect(result.range).toBe('7d')
    const [url] = fetchMock.mock.calls[0] as unknown as [string]
    expect(url).toBe('/api/v1/metrics/lead-time?range=7d&projectId=proj-2&bucket=week&top=3')

    // Defaults: range=30d and no projectId.
    fetchMock.mockClear()
    await fetchLeadTime()
    const [defaultUrl] = fetchMock.mock.calls[0] as unknown as [string]
    expect(defaultUrl).toBe('/api/v1/metrics/lead-time?range=30d')
  })
})
