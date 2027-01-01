import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Project } from '../../src/api/types'
import { DASHBOARD_PROJECT_STORAGE_KEY } from '../../src/lib/projectPreference'
import { useEventsStore } from '../../src/stores/events'
import { useProjectsStore } from '../../src/stores/projects'

const mocks = vi.hoisted(() => ({
  getDashboardSummary: vi.fn(),
  getDashboardLeaders: vi.fn(),
  getDashboardSeries: vi.fn(),
  getDashboardPending: vi.fn(),
  fetchLeadTime: vi.fn(),
}))

vi.mock('../../src/api/dashboard', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/dashboard')>()
  return {
    ...actual,
    getDashboardSummary: mocks.getDashboardSummary,
    getDashboardLeaders: mocks.getDashboardLeaders,
    getDashboardSeries: mocks.getDashboardSeries,
    getDashboardPending: mocks.getDashboardPending,
    fetchLeadTime: mocks.fetchLeadTime,
  }
})

import DashboardPage from '../../src/components/dashboard/DashboardPage.vue'

const NOW = Date.parse('2026-12-31T08:00:00Z')
const HOUR = 60 * 60 * 1000

const SUMMARY = {
  working: 2,
  idle: 3,
  error: 1,
  stalled: 4,
  byRole: {
    leader: { working: 1, idle: 2, error: 0, stalled: 0 },
    niuma: { working: 1, idle: 1, error: 1, stalled: 4 },
  },
}

const LEADERS = [
  {
    id: 'leader-1',
    name: '小王',
    status: 'busy',
    statusRaw: 'running',
    issueCount: 3,
    niumaCount: 2,
    nodeName: 'work-mac',
    runtime: 'codex',
    model: 'gpt-5',
    tokenTotal: 12345,
    uptimeSeconds: 5400,
    since: '2026-12-31T06:30:00Z',
  },
  {
    id: 'leader-2',
    name: '小李',
    status: 'idle',
    issueCount: 0,
    niumaCount: 0,
    nodeName: 'mac-2',
    runtime: 'claude',
    model: 'sonnet',
    tokenTotal: 800,
    uptimeSeconds: null,
    since: null,
  },
]

const SERIES = {
  range: '7d' as const,
  granularitySeconds: 10800,
  backfillNote: 'Token 事件自 2026-12-29 起',
  points: [
    { at: '2026-12-30T00:00:00Z', issueThroughput: 1, taskThroughput: 2, token: 100 },
    { at: '2026-12-31T00:00:00Z', issueThroughput: 3, taskThroughput: 4, token: 500 },
  ],
  tokenDataStart: '2026-12-30T00:00:00Z',
  taskDoneMissing: 2,
}

const PENDING = [
  {
    kind: 'final_rollup',
    requestMessageId: 'msg-1',
    roomId: 'room-1',
    title: '验收 #100',
    body: '请验收 #100',
    authorName: '小王',
    issueId: 'iss-1',
    issueNumber: 100,
    issueTitle: 'UI',
    createdAt: new Date(NOW - 2 * HOUR).toISOString(),
    age: '2 小时',
    stale: false,
    status: 'pending',
    link: '/rooms/room-1?thread=msg-1',
    projectIds: ['proj-1', 'proj-2'],
    multiProject: true,
  },
  {
    kind: 'proposal',
    requestMessageId: 'msg-2',
    roomId: 'room-2',
    title: '新需求',
    body: '提案摘要',
    authorName: '小李',
    taskId: 'task-1',
    taskNumber: 3,
    taskTitle: '修 bug',
    createdAt: new Date(NOW - 30 * 60 * 1000).toISOString(),
    projectIds: [],
  },
]

const LEAD_TIME = {
  range: '30d' as const,
  bucket: 'day',
  from: '2026-12-01T12:00:00Z',
  to: '2026-12-31T12:00:00Z',
  generatedAt: '2026-12-31T12:00:00Z',
  leadTime: {
    count: 4,
    p50Seconds: 3600,
    p90Seconds: 7200,
    meanSeconds: 4200,
    maxSeconds: 7200,
    buckets: [
      { at: '2026-12-30T00:00:00Z', count: 2, p50Seconds: 1800, p90Seconds: 3600, meanSeconds: 2000 },
      { at: '2026-12-31T00:00:00Z', count: 2, p50Seconds: 5400, p90Seconds: 7200, meanSeconds: 6400 },
    ],
  },
  stages: {
    queue: { count: 3, p50Seconds: 600, p90Seconds: 1200, meanSeconds: 900, missing: 1 },
    deliver: { count: 3, p50Seconds: 3000, p90Seconds: 6000, meanSeconds: 4500, missing: 1 },
  },
  approvals: {
    handback: { count: 2, p50Seconds: 120, p90Seconds: 240, meanSeconds: 180 },
    finalRollup: { count: 1, p50Seconds: 300, p90Seconds: 300, meanSeconds: 300 },
    proposal: { count: 0, p50Seconds: null, p90Seconds: null, meanSeconds: null },
    pendingTop: [
      {
        kind: 'handback',
        requestMessageId: 'm-hb',
        roomId: 'r1',
        issueId: 'i1',
        issueNumber: 7,
        issueTitle: '等待项',
        taskId: 't1',
        createdAt: '2026-12-30T00:00:00Z',
        waitSeconds: 129600,
      },
    ],
  },
  taskCycle: { count: 2, p50Seconds: 1800, p90Seconds: 3600, meanSeconds: 2700, missing: 1 },
  slowest: [
    { kind: 'taskCycle', issueId: 'i1', issueNumber: 7, issueTitle: '等待项', taskId: 't1', seconds: 7200, at: '2026-12-30T00:00:00Z' },
    { kind: 'approval', approvalKind: 'final_rollup', issueId: 'i1', issueNumber: 7, issueTitle: '等待项', seconds: 4800, at: '2026-12-29T00:00:00Z' },
  ],
  basis: { issuesTotal: 5, acceptedWithClosedAt: 4, missingStages: 2, requestsDecided: 3, tasksTotal: 4, tasksWithDoneAt: 2, notes: ['note'] },
}

function mountPage(onNavigate = vi.fn()) {
  return mount(DashboardPage, {
    props: { route: { name: 'dashboard' }, onNavigate },
  })
}

function seedProjects() {
  const store = useProjectsStore()
  store.projects = [
    { id: 'proj-1', name: '项目一', status: 'active' } as Project,
    { id: 'proj-2', name: '项目二', status: 'active' } as Project,
  ]
  store.loaded = true
}

beforeEach(() => {
  vi.clearAllMocks()
  seedProjects()
  mocks.getDashboardSummary.mockResolvedValue(SUMMARY)
  mocks.getDashboardLeaders.mockResolvedValue(LEADERS)
  mocks.getDashboardSeries.mockResolvedValue(SERIES)
  mocks.getDashboardPending.mockResolvedValue({ items: PENDING, total: PENDING.length })
  mocks.fetchLeadTime.mockResolvedValue(LEAD_TIME)
})

describe('DashboardPage', () => {
  it('renders status counts, Leader rows, three charts and the pending list', async () => {
    const onNavigate = vi.fn()
    const wrapper = mountPage(onNavigate)
    await flushPromises()

    expect(mocks.getDashboardSummary).toHaveBeenCalledTimes(1)
    expect(mocks.getDashboardLeaders).toHaveBeenCalledWith(undefined)
    expect(mocks.getDashboardSeries).toHaveBeenCalledWith('7d', undefined)
    expect(mocks.getDashboardPending).toHaveBeenCalledWith(undefined)

    // A. Global status counts
    expect(wrapper.get('[data-testid="dash-status-working"]').text()).toContain('2')
    expect(wrapper.get('[data-testid="dash-status-idle"]').text()).toContain('3')
    expect(wrapper.get('[data-testid="dash-status-error"]').text()).toContain('1')
    expect(wrapper.get('[data-testid="dash-status-stalled"]').text()).toContain('4')
    expect(wrapper.get('[data-testid="dash-status-working"]').attributes('title')).toContain('Leader 1')

    // B. Leader panel only lists Leader rows with all requested columns
    const rows = wrapper.findAll('[data-testid="dash-leader-row"]')
    expect(rows).toHaveLength(2)
    expect(rows[0]!.text()).toContain('小王')
    expect(rows[0]!.get('[data-testid="dash-leader-issues"]').text()).toBe('3')
    expect(rows[0]!.get('[data-testid="dash-leader-niumas"]').text()).toBe('2')
    expect(rows[0]!.text()).toContain('work-mac · codex · gpt-5')
    expect(rows[0]!.get('[data-testid="dash-leader-tokens"]').text()).toBe('12.3k')
    expect(rows[0]!.get('[data-testid="dash-leader-uptime"]').text()).toBe('1 小时 30 分')
    // Unknown uptime is 未知 (never 0 seconds) and the explanation is visible
    expect(rows[1]!.get('[data-testid="dash-leader-uptime"]').text()).toBe('未知')
    expect(rows[1]!.get('[data-testid="dash-leader-uptime"]').attributes('title')).toBe('从下次启动起记录')
    expect(wrapper.get('[data-testid="dash-leader-uptime-note"]').text()).toContain('从下次启动起记录')
    expect(wrapper.text()).not.toContain('CoS')

    // C. Three charts
    expect(wrapper.find('[data-testid="dash-chart-issue"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="dash-chart-task"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="dash-chart-token"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="dash-chart-issue"]').text()).toContain('4')
    expect(wrapper.get('[data-testid="dash-chart-task"]').text()).toContain('6')
    expect(wrapper.get('[data-testid="dash-chart-token"]').text()).toContain('600')
    expect(wrapper.find('[data-testid="dash-chart-issue-empty"]').exists()).toBe(false)
    // Done tasks without a done time are called out on the Task chart
    expect(wrapper.get('[data-testid="dash-chart-task-note"]').text()).toContain('2 个 task 缺完成时间')
    expect(wrapper.find('[data-testid="dash-chart-issue-note"]').exists()).toBe(false)

    // D. Pending requests (read-only list + click jumps to the request message)
    const pendingRows = wrapper.findAll('[data-testid="dash-pending-row"]')
    expect(pendingRows).toHaveLength(2)
    expect(pendingRows[0]!.text()).toContain('Final Rollup')
    expect(pendingRows[0]!.text()).toContain('验收 #100')
    expect(pendingRows[0]!.text()).toContain('请验收 #100')
    expect(pendingRows[0]!.text()).toContain('小王')
    expect(pendingRows[0]!.text()).toContain('#100 UI')
    expect(pendingRows[0]!.text()).toContain('等待 2 小时')
    expect(pendingRows[0]!.text()).toContain('多项目')
    expect(pendingRows[1]!.text()).toContain('task #3 修 bug')
    expect(pendingRows[1]!.text()).toContain('未归属')
    await pendingRows[0]!.trigger('click')
    expect(onNavigate).toHaveBeenCalledWith('/rooms/room-1?thread=msg-1')
  })

  it('re-fetches project-scoped sections and keeps the global summary untouched when filters change', async () => {
    const wrapper = mountPage()
    await flushPromises()

    // Range switch -> series re-fetch with the new range
    mocks.getDashboardSeries.mockResolvedValueOnce({ range: '24h', granularitySeconds: 10800, points: [] })
    await wrapper.get('[data-testid="dash-range-24h"]').trigger('click')
    await flushPromises()
    expect(mocks.getDashboardSeries).toHaveBeenLastCalledWith('24h', undefined)
    expect(wrapper.find('[data-testid="dash-chart-issue-empty"]').exists()).toBe(true)

    // Project filter -> leaders/series/pending re-fetch with projectId
    await wrapper.get('[data-testid="dash-project-select"]').trigger('click')
    const option = wrapper
      .findAll('[role="option"]')
      .find((node) => node.attributes('data-value') === 'proj-1')
    expect(option).toBeTruthy()
    await option!.trigger('click')
    await flushPromises()
    expect(mocks.getDashboardLeaders).toHaveBeenLastCalledWith('proj-1')
    expect(mocks.getDashboardSeries).toHaveBeenLastCalledWith('24h', 'proj-1')
    expect(mocks.getDashboardPending).toHaveBeenLastCalledWith('proj-1')
    expect(mocks.getDashboardSummary).toHaveBeenCalledTimes(1)
  })

  it('marks the token data start on the token chart when the range begins before it', async () => {
    const wrapper = mountPage()
    await flushPromises()

    // 7d starts before the data start only if recording started recently; "all" always reaches before it
    mocks.getDashboardSeries.mockResolvedValueOnce({ ...SERIES, range: 'all' })
    await wrapper.get('[data-testid="dash-range-all"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="dash-chart-token-note"]').text()).toContain('数据从')
    expect(wrapper.get('[data-testid="dash-chart-token-note"]').text()).toContain('开始记录')
  })

  it('says token recording has not started when tokenDataStart is null', async () => {
    mocks.getDashboardSeries.mockResolvedValue({ ...SERIES, tokenDataStart: null, points: [] })
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.get('[data-testid="dash-chart-token-note"]').text()).toContain('从第一次产生用量起开始记录')
  })

  it('renders without errors against an old backend that omits the new fields', async () => {
    mocks.getDashboardSeries.mockResolvedValue({ range: '7d', granularitySeconds: 10800, points: [] })
    mocks.getDashboardLeaders.mockResolvedValue([
      { id: 'leader-old', name: '旧 Leader', status: 'idle', issueCount: 0, niumaCount: 0, tokenTotal: 0 },
    ])
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.find('[data-testid^="dash-error"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="dash-leader-uptime"]').text()).toBe('未知')
    expect(wrapper.find('[data-testid="dash-chart-token-note"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="dash-chart-task-note"]').exists()).toBe(false)
  })

  it('shows the pending empty state and an error banner when the API fails', async () => {
    mocks.getDashboardPending.mockResolvedValue({ items: [], total: 0 })
    const empty = mountPage()
    await flushPromises()
    expect(empty.find('[data-testid="dash-pending-empty"]').exists()).toBe(true)

    mocks.getDashboardSummary.mockRejectedValueOnce(new Error('没有权限'))
    mocks.getDashboardLeaders.mockRejectedValueOnce(new Error('没有权限'))
    mocks.getDashboardSeries.mockRejectedValueOnce(new Error('没有权限'))
    mocks.getDashboardPending.mockRejectedValueOnce(new Error('没有权限'))
    const failed = mountPage()
    await flushPromises()
    expect(failed.find('[data-testid^="dash-error"]').exists()).toBe(true)
  })
})

describe('DashboardPage live refresh', () => {
  beforeEach(() => {
    // Fake only the timers the page uses; flushPromises relies on setImmediate.
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('re-fetches summary and leaders when agent status or working state changes', async () => {
    const wrapper = mountPage()
    await flushPromises()
    mocks.getDashboardSummary.mockClear()
    mocks.getDashboardLeaders.mockClear()
    mocks.getDashboardPending.mockClear()
    mocks.getDashboardSeries.mockClear()

    useEventsStore().dashboardAgentsSeq += 1
    await flushPromises()
    expect(mocks.getDashboardSummary).not.toHaveBeenCalled() // still inside the coalescing window
    await vi.advanceTimersByTimeAsync(1000)

    expect(mocks.getDashboardSummary).toHaveBeenCalledTimes(1)
    expect(mocks.getDashboardLeaders).toHaveBeenCalledTimes(1)
    expect(mocks.getDashboardPending).not.toHaveBeenCalled()
    expect(mocks.getDashboardSeries).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('merges a burst of events into one refresh per kind', async () => {
    const wrapper = mountPage()
    await flushPromises()
    mocks.getDashboardSummary.mockClear()
    mocks.getDashboardPending.mockClear()

    const events = useEventsStore()
    for (let seq = 1; seq <= 5; seq += 1) {
      events.dashboardAgentsSeq += 1
      events.dashboardApprovalsSeq += 1
      await flushPromises()
    }
    await vi.advanceTimersByTimeAsync(1000)

    expect(mocks.getDashboardSummary).toHaveBeenCalledTimes(1)
    expect(mocks.getDashboardPending).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('re-fetches pending only when a request or decision card arrives', async () => {
    const wrapper = mountPage()
    await flushPromises()
    mocks.getDashboardSummary.mockClear()
    mocks.getDashboardLeaders.mockClear()
    mocks.getDashboardPending.mockClear()
    mocks.getDashboardPending.mockResolvedValueOnce({ items: [], total: 0 })

    useEventsStore().dashboardApprovalsSeq += 1
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1000)
    await flushPromises()

    expect(mocks.getDashboardPending).toHaveBeenCalledTimes(1)
    expect(mocks.getDashboardSummary).not.toHaveBeenCalled()
    expect(mocks.getDashboardLeaders).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="dash-pending-empty"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('updates counts in place without showing the skeleton', async () => {
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.get('[data-testid="dash-status-working"]').text()).toContain('2')

    mocks.getDashboardSummary.mockResolvedValueOnce({ ...SUMMARY, working: 7 })
    useEventsStore().dashboardAgentsSeq += 1
    await flushPromises()
    // Nothing is replaced by the skeleton while the refresh is pending.
    expect(wrapper.find('[data-testid="dash-status-working"]').exists()).toBe(true)
    await vi.advanceTimersByTimeAsync(1000)
    await flushPromises()

    expect(wrapper.get('[data-testid="dash-status-working"]').text()).toContain('7')
    wrapper.unmount()
  })

  it('does not let a slower, older response overwrite a newer one', async () => {
    const wrapper = mountPage()
    await flushPromises()

    let resolveOld!: (value: typeof SUMMARY) => void
    mocks.getDashboardSummary.mockImplementationOnce(
      () => new Promise<typeof SUMMARY>((resolve) => { resolveOld = resolve }),
    )
    const events = useEventsStore()
    events.dashboardAgentsSeq += 1
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1000) // first refresh now in flight, unresolved

    mocks.getDashboardSummary.mockResolvedValueOnce({ ...SUMMARY, working: 9 })
    events.dashboardAgentsSeq += 1
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1000)
    await flushPromises()
    expect(wrapper.get('[data-testid="dash-status-working"]').text()).toContain('9')

    resolveOld({ ...SUMMARY, working: 1 }) // the older response arrives last
    await flushPromises()
    expect(wrapper.get('[data-testid="dash-status-working"]').text()).toContain('9')
    wrapper.unmount()
  })

  it('cancels a pending live refresh when the page is left', async () => {
    const wrapper = mountPage()
    await flushPromises()
    mocks.getDashboardSummary.mockClear()
    mocks.getDashboardLeaders.mockClear()

    useEventsStore().dashboardAgentsSeq += 1
    await flushPromises()
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(5000)

    expect(mocks.getDashboardSummary).not.toHaveBeenCalled()
    expect(mocks.getDashboardLeaders).not.toHaveBeenCalled()
  })

  it('shows a just-started Leader as 刚启动 (0 seconds), not 未知', async () => {
    mocks.getDashboardLeaders.mockResolvedValue([{ ...LEADERS[0], uptimeSeconds: 0 }])
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.get('[data-testid="dash-leader-uptime"]').text()).toBe('刚启动')
    expect(wrapper.find('[data-testid="dash-leader-uptime-note"]').exists()).toBe(false)
    wrapper.unmount()
  })
})

describe('DashboardPage gaps, states and per-field errors (#229)', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('draws the token curve from the bucket that contains tokenDataStart, leaving earlier buckets blank', async () => {
    // Buckets every 3h; the start (03:00) falls inside the 02:00 bucket, so the line starts there.
    const at = (hoursFromNow: number) => new Date(NOW - hoursFromNow * HOUR).toISOString()
    const points = [
      { at: at(12), issueThroughput: 0, taskThroughput: 0, token: 100 },
      { at: at(9), issueThroughput: 0, taskThroughput: 0, token: 200 },
      { at: at(6), issueThroughput: 0, taskThroughput: 0, token: 300 },
      { at: at(3), issueThroughput: 0, taskThroughput: 0, token: 400 },
      { at: at(0), issueThroughput: 0, taskThroughput: 0, token: 500 },
    ]
    mocks.getDashboardSeries.mockResolvedValue({
      range: '7d',
      granularitySeconds: 10800,
      points,
      tokenDataStart: at(5),
    })
    const wrapper = mountPage()
    await flushPromises()

    const line = wrapper.get('[data-testid="dash-chart-token"] polyline').attributes('points')!
    const coords = line.trim().split(' ')
    // Three drawn buckets (the 06h, 03h and now buckets), not five; no dot for 0.
    expect(coords).toHaveLength(3)
    expect(wrapper.find('[data-testid="dash-chart-token"] circle').exists()).toBe(false)
    // First drawn point sits at its own position on the full axis (index 2 of 5), not at the left edge.
    expect(coords[0]!.startsWith('160.0,')).toBe(true)
    // Total counts only recorded buckets: 300 + 400 + 500 = 1200 -> 1.2k.
    expect(wrapper.get('[data-testid="dash-chart-token"]').text()).toContain('1.2k')
  })

  it('shows no token line at all when recording has not started (tokenDataStart null)', async () => {
    mocks.getDashboardSeries.mockResolvedValue({
      range: '7d',
      granularitySeconds: 10800,
      points: [{ at: new Date(NOW).toISOString(), issueThroughput: 0, taskThroughput: 0, token: 0 }],
      tokenDataStart: null,
    })
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.find('[data-testid="dash-chart-token"] polyline').exists()).toBe(false)
    expect(wrapper.find('[data-testid="dash-chart-token"] circle').exists()).toBe(false)
    expect(wrapper.get('[data-testid="dash-chart-token-empty"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="dash-chart-token-note"]').text()).toContain('从第一次产生用量起开始记录')
  })

  it('shows sleeping and stopped Leaders as 未运行, and 未知 only for a real unknown', async () => {
    mocks.getDashboardLeaders.mockResolvedValue([
      { id: 'l-sleep', name: '睡眠', status: 'idle', processState: 'sleeping', issueCount: 0, niumaCount: 0, tokenTotal: 0, uptimeSeconds: null },
      { id: 'l-stop', name: '停止', status: 'stopped', processState: 'stopped', issueCount: 0, niumaCount: 0, tokenTotal: 0, uptimeSeconds: null },
      { id: 'l-unk', name: '未知', status: 'busy', processState: 'active', issueCount: 0, niumaCount: 0, tokenTotal: 0, uptimeSeconds: null },
    ])
    const wrapper = mountPage()
    await flushPromises()
    const rows = wrapper.findAll('[data-testid="dash-leader-row"]')
    expect(rows[0]!.get('[data-testid="dash-leader-uptime"]').text()).toBe('未运行')
    expect(rows[1]!.get('[data-testid="dash-leader-uptime"]').text()).toBe('未运行')
    expect(rows[2]!.get('[data-testid="dash-leader-uptime"]').text()).toBe('未知')
    expect(wrapper.get('[data-testid="dash-leader-uptime-note"]').exists()).toBe(true)
  })

  it('leaves out the unknown-uptime caption when no row is really unknown', async () => {
    mocks.getDashboardLeaders.mockResolvedValue([
      { id: 'l-sleep', name: '睡眠', status: 'idle', processState: 'sleeping', issueCount: 0, niumaCount: 0, tokenTotal: 0, uptimeSeconds: null },
    ])
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.get('[data-testid="dash-leader-uptime"]').text()).toBe('未运行')
    expect(wrapper.find('[data-testid="dash-leader-uptime-note"]').exists()).toBe(false)
  })

  it('states the total when more requests are pending than listed, marks multi-project cards, and lists every issue number', async () => {
    mocks.getDashboardPending.mockResolvedValue({
      total: 7,
      items: [
        {
          kind: 'final_rollup',
          requestMessageId: 'msg-m',
          roomId: 'room-1',
          title: '跨项目验收',
          body: '跨项目验收',
          multiProject: true,
          projectIds: ['proj-1', 'proj-2'],
          targets: [
            { issueId: 'i1', issueNumber: 100, issueTitle: 'UI' },
            { issueId: 'i2', issueNumber: 101, issueTitle: 'API' },
            { issueId: 'i3', issueNumber: 102 },
          ],
          createdAt: new Date(NOW - HOUR).toISOString(),
          link: '/rooms/room-1?thread=msg-m',
        },
        {
          kind: 'handback',
          requestMessageId: 'msg-h',
          roomId: 'room-1',
          body: '交回',
          createdAt: new Date(NOW - HOUR).toISOString(),
        },
      ],
    })
    const wrapper = mountPage()
    await flushPromises()

    expect(wrapper.get('[data-testid="dash-pending-total"]').text()).toBe('共 7 条，显示最早的 2 条')
    const multi = wrapper.findAll('[data-testid="dash-pending-row"]')[0]!
    expect(multi.get('[data-testid="dash-pending-multi"]').text()).toBe('多项目')
    // Every issue number is shown; titles go to the tooltip, which carries the full label.
    expect(multi.get('[data-testid="dash-pending-target"]').text()).toBe('#100 #101 #102')
    const fullLabel = multi.get('[data-testid="dash-pending-target"]').attributes('title')!
    expect(fullLabel).toContain('#100 UI')
    expect(fullLabel).toContain('#101 API')
    expect(fullLabel).toContain('#102')
    expect(wrapper.findAll('[data-testid="dash-pending-row"]')[1]!.find('[data-testid="dash-pending-multi"]').exists()).toBe(false)
  })

  it('keeps an error until the failing field loads again, without clearing another field’s error', async () => {
    const wrapper = mountPage()
    await flushPromises()

    // Series fails on a range switch.
    mocks.getDashboardSeries.mockRejectedValueOnce(new Error('系统繁忙'))
    await wrapper.get('[data-testid="dash-range-24h"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid^="dash-error"]').text()).toContain('系统繁忙')

    // Pending fails on an approval event, then succeeds on the next one.
    mocks.getDashboardPending.mockRejectedValueOnce(new Error('待审批失败'))
    useEventsStore().dashboardApprovalsSeq += 1
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1000)
    await flushPromises()
    expect(wrapper.get('[data-testid^="dash-error"]').text()).toContain('系统繁忙')

    useEventsStore().dashboardApprovalsSeq += 1
    await vi.advanceTimersByTimeAsync(1000)
    await flushPromises()
    // Pending recovered, but series is still failing: its banner stays.
    expect(wrapper.get('[data-testid^="dash-error"]').text()).toContain('系统繁忙')

    // Series loads again: the banner goes away.
    await wrapper.get('[data-testid="dash-range-7d"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid^="dash-error"]').exists()).toBe(false)
  })

  it('never shows default zeros before the first full load, even when a range change lands first', async () => {
    let resolveSummary: (value: unknown) => void = () => {}
    mocks.getDashboardSummary.mockReturnValueOnce(
      new Promise((resolve) => {
        resolveSummary = resolve
      }),
    )
    const wrapper = mountPage()
    await flushPromises()
    // Summary is still outstanding; a range change finishes its own fetches first.
    await wrapper.get('[data-testid="dash-range-24h"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="dash-status-working"]').exists()).toBe(false)
    // Sections load independently: Leaders are already shown; only the summary is a skeleton.
    expect(wrapper.findAll('[data-testid="dash-leader-row"]')).toHaveLength(2)

    resolveSummary(SUMMARY)
    await flushPromises()
    expect(wrapper.get('[data-testid="dash-status-working"]').text()).toContain('2')
  })
})

describe('DashboardPage sections load on their own (#228)', () => {
  it('shows only the failing section as an error; the others keep their data', async () => {
    mocks.getDashboardPending.mockRejectedValueOnce(new Error('待审批接口 500'))
    const wrapper = mountPage()
    await flushPromises()

    expect(wrapper.get('[data-testid="dash-error-pending"]').text()).toContain('待审批接口 500')
    // Pending shows neither a skeleton nor a fake empty state while it is in error.
    expect(wrapper.find('[data-testid="dash-pending-empty"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="dash-pending-row"]').exists()).toBe(false)
    // Everything else renders normally.
    expect(wrapper.get('[data-testid="dash-status-working"]').text()).toContain('2')
    expect(wrapper.findAll('[data-testid="dash-leader-row"]')).toHaveLength(2)
    expect(wrapper.find('[data-testid="dash-chart-issue"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid^="dash-error-summary"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid^="dash-error-leaders"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid^="dash-error-series"]').exists()).toBe(false)
  })

  it('shows a section error in place of its skeleton when that section never loads', async () => {
    mocks.getDashboardLeaders.mockRejectedValueOnce(new Error('leaders 500'))
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.get('[data-testid="dash-error-leaders"]').text()).toContain('leaders 500')
    expect(wrapper.find('[data-testid="dash-leader-row"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="dash-leaders-empty"]').exists()).toBe(false)
  })

  it('never shows the backfill note, which is written for developers', async () => {
    mocks.getDashboardSeries.mockResolvedValue({ ...SERIES, backfillNote: 'backfilled from turns log; 12-29..31 unknown' })
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.text()).not.toContain('backfilled')
    expect(wrapper.find('[data-testid="dash-series-note"]').exists()).toBe(false)
  })

  it('aligns every pending type tag in a fixed-width column', async () => {
    const wrapper = mountPage()
    await flushPromises()
    const kinds = wrapper.findAll('.dash-pending-kind')
    expect(kinds).toHaveLength(PENDING.length)
    expect(kinds[0]!.text()).toContain('Final Rollup')
  })
})

describe('DashboardPage UI language polish (#112 T112-5)', () => {
  it('uses the shared compact EmptyState for empty sections and charts', async () => {
    mocks.getDashboardLeaders.mockResolvedValue([])
    mocks.getDashboardPending.mockResolvedValue({ items: [], total: 0 })
    mocks.getDashboardSeries.mockResolvedValue({ range: '7d', granularitySeconds: 10800, points: [] })
    const wrapper = mountPage()
    await flushPromises()

    for (const id of ['dash-leaders-empty', 'dash-pending-empty', 'dash-chart-issue-empty']) {
      const el = wrapper.get(`[data-testid="${id}"]`)
      expect(el.classes()).toContain('ui-empty')
      expect(el.classes()).toContain('ui-empty--compact')
    }
    expect(wrapper.get('[data-testid="dash-chart-issue-empty"]').text()).toContain('暂无数据')
  })

  it('exposes full text via title and makes the leader table a keyboard-focusable region', async () => {
    const wrapper = mountPage()
    await flushPromises()

    const name = wrapper.get('[data-testid="dash-leader-row"] .dash-cell--name')
    expect(name.attributes('title')).toBe('小王')
    expect(wrapper.get('.dash-pending-title').attributes('title')).toBe('验收 #100')
    expect(wrapper.get('.dash-pending-summary').attributes('title')).toBe('请验收 #100')

    const wrap = wrapper.get('.dash-table-wrap')
    expect(wrap.attributes('tabindex')).toBe('0')
    expect(wrap.attributes('role')).toBe('region')
    expect(wrap.attributes('aria-label')).toBe('Leader 面板')
  })

  it('keeps the UI language contract in source (max-width, focus-visible, line-height token, disabled opacity)', async () => {
    const { readFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const sfc = readFileSync(
      resolve(process.cwd(), 'src/components/dashboard/DashboardPage.vue'),
      'utf8',
    )

    expect(sfc).toMatch(
      /\.dash-page\s*\{[^}]*max-width:\s*var\(--layout-content-max\);[^}]*margin:\s*0 auto;/,
    )
    for (const selector of ['.dash-range__btn', '.dash-pending-row', '.dash-table-wrap']) {
      expect(sfc).toMatch(
        new RegExp(
          `\\${selector}:focus-visible\\s*\\{[^}]*outline:\\s*2px solid var\\(--copper\\)`,
        ),
      )
    }
    expect(sfc).toMatch(/line-height:\s*var\(--line-height-1-1\)/)
    expect(sfc).not.toMatch(/line-height:\s*1\.1\s*;/)
    expect(sfc).toMatch(
      /\.dash-pending-row:disabled\s*\{[^}]*opacity:\s*var\(--disabled-opacity\)/,
    )
    expect(sfc).not.toMatch(/opacity:\s*0\.75/)

    const tokens = readFileSync(resolve(process.cwd(), 'src/styles/tokens.css'), 'utf8')
    expect(tokens).toMatch(/--line-height-1-1:\s*1\.1;/)
  })

  it('tokenizes the trend range control and keeps it aligned with the section title (#135)', async () => {
    const { readFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const sfc = readFileSync(
      resolve(process.cwd(), 'src/components/dashboard/DashboardPage.vue'),
      'utf8',
    )

    // Both range heads (趋势 / Lead time) let the row own the bottom spacing so
    // the control centres on the title instead of the title's 12px margin box.
    expect(sfc.match(/class="dash-section-head dash-section-head--range"/g)).toHaveLength(2)
    expect(sfc).toMatch(
      /\.dash-section-head--range\s*\{[^}]*margin-bottom:\s*var\(--space-3\);/,
    )
    expect(sfc).toMatch(
      /\.dash-section-head--range\s+:deep\(\.set-head\)\s*\{[^}]*margin-bottom:\s*0;/,
    )

    // Container outline matches the other dashboard controls; the active
    // segment is the copper-soft selected fill, not a solid --ink block.
    expect(sfc).toMatch(
      /\.dash-range\s*\{[^}]*border:\s*1px solid var\(--hair-strong\);[^}]*border-radius:\s*var\(--radius-md\);/,
    )
    expect(sfc).toMatch(/\.dash-range__btn:hover\s*\{[^}]*background:\s*var\(--sheet-2\);/)
    expect(sfc).toMatch(
      /\.dash-range__btn\.is-active\s*\{[^}]*background:\s*var\(--copper-soft\);[^}]*color:\s*var\(--copper-ink\);/,
    )
    expect(sfc).not.toMatch(/\.dash-range__btn\.is-active\s*\{[^}]*background:\s*var\(--ink\)/)
    expect(sfc).not.toMatch(/\.dash-range__btn\s*\{[^}]*font-size:\s*var\(--font-size-xs\)/)

    // Phone hit area: the last sub-44px dashboard control (A-08 leftover);
    // #136 now expresses it through the shared --control-height token (44px).
    expect(sfc).toMatch(
      /@media \(max-width: 720px\)\s*\{\s*\.dash-range__btn\s*\{[^}]*min-height:\s*var\(--control-height\);/,
    )
  })
})

describe('DashboardPage lead time summary (#128 T3)', () => {
  it('renders p50/p90/mean, stages, trend, approval breakdown, pendingTop and slowest', async () => {
    const wrapper = mountPage()
    await flushPromises()

    expect(mocks.fetchLeadTime).toHaveBeenCalledWith({ projectId: undefined, range: '30d' })
    expect(wrapper.get('[data-testid="dash-leadtime-p50"]').text()).toContain('1 小时')
    expect(wrapper.get('[data-testid="dash-leadtime-p50"]').text()).toContain('样本 4')
    expect(wrapper.get('[data-testid="dash-leadtime-p90"]').text()).toContain('2 小时')
    expect(wrapper.get('[data-testid="dash-leadtime-mean"]').text()).toContain('1 小时 10 分')
    expect(wrapper.get('[data-testid="dash-leadtime-queue"]').text()).toContain('P50 10 分钟')
    expect(wrapper.get('[data-testid="dash-leadtime-queue"]').text()).toContain('1 条缺审计')
    expect(wrapper.get('[data-testid="dash-leadtime-deliver"]').text()).toContain('P50 50 分钟')
    expect(wrapper.get('[data-testid="dash-leadtime-task-cycle"]').text()).toContain('1 条缺 done_at')

    // Trend chart renders the buckets (not the empty state).
    expect(wrapper.find('[data-testid="dash-leadtime-trend"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="dash-leadtime-trend-empty"]').exists()).toBe(false)

    // Approval breakdown: handback / final_rollup / proposal with counts.
    expect(wrapper.get('[data-testid="dash-leadtime-approval-handback"]').text()).toContain('P50 2 分钟')
    expect(wrapper.get('[data-testid="dash-leadtime-approval-handback"]').text()).toContain('n=2')
    expect(wrapper.get('[data-testid="dash-leadtime-approval-final_rollup"]').text()).toContain('P50 5 分钟')
    expect(wrapper.get('[data-testid="dash-leadtime-approval-proposal"]').text()).toContain('n=0')

    // pendingTop + slowest rows.
    const pendingRows = wrapper.findAll('[data-testid="dash-leadtime-pending-row"]')
    expect(pendingRows).toHaveLength(1)
    expect(pendingRows[0]!.text()).toContain('Handback')
    expect(pendingRows[0]!.text()).toContain('#7 等待项')
    expect(pendingRows[0]!.text()).toContain('等待 1 天 12 小时')

    const slowRows = wrapper.findAll('[data-testid="dash-leadtime-slowest-row"]')
    expect(slowRows).toHaveLength(2)
    expect(slowRows[0]!.text()).toContain('Task 周期')
    expect(slowRows[0]!.text()).toContain('2 小时')
    expect(slowRows[1]!.text()).toContain('审批等待 · Final Rollup')
    expect(slowRows[1]!.text()).toContain('1 小时 20 分')

    expect(wrapper.get('[data-testid="dash-leadtime-basis"]').text()).toContain('accepted 样本 4/5')
    expect(wrapper.get('[data-testid="dash-leadtime-basis"]').text()).toContain('缺审计 2')
  })

  it('has its own 7d|30d|all range that only refetches lead time', async () => {
    const wrapper = mountPage()
    await flushPromises()
    mocks.getDashboardSeries.mockClear()
    mocks.fetchLeadTime.mockClear()

    await wrapper.get('[data-testid="dash-leadtime-range-7d"]').trigger('click')
    await flushPromises()
    expect(mocks.fetchLeadTime).toHaveBeenLastCalledWith({ projectId: undefined, range: '7d' })
    expect(mocks.getDashboardSeries).not.toHaveBeenCalled()

    await wrapper.get('[data-testid="dash-leadtime-range-all"]').trigger('click')
    await flushPromises()
    expect(mocks.fetchLeadTime).toHaveBeenLastCalledWith({ projectId: undefined, range: 'all' })
    expect(wrapper.get('[data-testid="dash-leadtime-range-all"]').classes()).toContain('is-active')
  })

  it('follows the project filter', async () => {
    const wrapper = mountPage()
    await flushPromises()
    await wrapper.get('[data-testid="dash-project-select"]').trigger('click')
    const option = wrapper
      .findAll('[role="option"]')
      .find((node) => node.attributes('data-value') === 'proj-1')
    expect(option).toBeTruthy()
    await option!.trigger('click')
    await flushPromises()
    expect(mocks.fetchLeadTime).toHaveBeenLastCalledWith({ projectId: 'proj-1', range: '30d' })
  })

  it('shows a muted empty state when the range has no accepted samples', async () => {
    mocks.fetchLeadTime.mockResolvedValue({
      ...LEAD_TIME,
      leadTime: {
        ...LEAD_TIME.leadTime,
        count: 0,
        p50Seconds: null,
        p90Seconds: null,
        meanSeconds: null,
        maxSeconds: null,
        buckets: [],
      },
    })
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.get('[data-testid="dash-leadtime-empty"]').text()).toContain('样本 0')
    expect(wrapper.get('[data-testid="dash-leadtime-p50"]').text()).toContain('—')
    expect(wrapper.find('[data-testid="dash-leadtime-trend-empty"]').exists()).toBe(true)
  })

  it('isolates a lead time error to its own section', async () => {
    mocks.fetchLeadTime.mockRejectedValueOnce(new Error('lead time 500'))
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.get('[data-testid="dash-error-leadtime"]').text()).toContain('lead time 500')
    expect(wrapper.find('[data-testid="dash-leadtime-p50"]').exists()).toBe(false)
    // Other sections still render.
    expect(wrapper.get('[data-testid="dash-status-working"]').text()).toContain('2')
    expect(wrapper.find('[data-testid="dash-chart-issue"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="dash-pending-row"]').exists()).toBe(true)
  })
})

describe('DashboardPage remembered project filter (#134)', () => {
  async function pickProject(wrapper: ReturnType<typeof mountPage>, value: string): Promise<void> {
    await wrapper.get('[data-testid="dash-project-select"]').trigger('click')
    const option = wrapper
      .findAll('[role="option"]')
      .find((node) => node.attributes('data-value') === value)
    expect(option, `option ${JSON.stringify(value)}`).toBeTruthy()
    await option!.trigger('click')
    await flushPromises()
  }

  it('restores the remembered project on mount and scopes the project-dimensional fetch to it', async () => {
    localStorage.setItem(DASHBOARD_PROJECT_STORAGE_KEY, 'proj-2')
    const wrapper = mountPage()
    await flushPromises()

    expect(wrapper.get('[data-testid="dash-project-select"]').text()).toContain('项目二')
    expect(mocks.getDashboardLeaders).toHaveBeenCalledWith('proj-2')
    expect(mocks.getDashboardSeries).toHaveBeenCalledWith('7d', 'proj-2')
    expect(mocks.getDashboardPending).toHaveBeenCalledWith('proj-2')
    expect(mocks.fetchLeadTime).toHaveBeenCalledWith({ projectId: 'proj-2', range: '30d' })
    // The global status summary never takes a project filter.
    expect(mocks.getDashboardSummary).toHaveBeenCalledTimes(1)
  })

  it('persists every choice, including 全部项目 as an explicit empty value', async () => {
    const wrapper = mountPage()
    await flushPromises()
    expect(localStorage.getItem(DASHBOARD_PROJECT_STORAGE_KEY)).toBeNull()

    await pickProject(wrapper, 'proj-1')
    expect(localStorage.getItem(DASHBOARD_PROJECT_STORAGE_KEY)).toBe('proj-1')
    expect(mocks.getDashboardLeaders).toHaveBeenLastCalledWith('proj-1')

    await pickProject(wrapper, '')
    expect(localStorage.getItem(DASHBOARD_PROJECT_STORAGE_KEY)).toBe('')
    expect(mocks.getDashboardLeaders).toHaveBeenLastCalledWith(undefined)
  })

  it('falls back to 全部项目 and drops a remembered project that no longer exists', async () => {
    localStorage.setItem(DASHBOARD_PROJECT_STORAGE_KEY, 'proj-gone')
    const wrapper = mountPage()
    await flushPromises()

    expect(wrapper.get('[data-testid="dash-project-select"]').text()).toContain('全部项目')
    expect(mocks.getDashboardLeaders).toHaveBeenCalledWith(undefined)
    expect(localStorage.getItem(DASHBOARD_PROJECT_STORAGE_KEY)).toBeNull()
  })

  it('keeps working (without persisting) when storage throws', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('storage disabled')
    })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('storage disabled')
    })
    const wrapper = mountPage()
    await flushPromises()
    expect(mocks.getDashboardLeaders).toHaveBeenCalledWith(undefined)

    await pickProject(wrapper, 'proj-1')
    expect(wrapper.get('[data-testid="dash-project-select"]').text()).toContain('项目一')
    expect(mocks.getDashboardLeaders).toHaveBeenLastCalledWith('proj-1')
  })
})
