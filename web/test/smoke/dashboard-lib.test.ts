import { describe, expect, it } from 'vitest'
import {
  chartGeometry,
  dashboardPendingPath,
  formatLeadSeconds,
  formatTokenTotal,
  formatUptime,
  formatWaitDuration,
  leadTimeBasisNote,
  leadTimeSlowKindLabel,
  leaderStatusDot,
  leaderStatusLabel,
  pendingMultiProject,
  leaderUptimeHint,
  leaderUptimeLabel,
  leaderUptimeUnknown,
  maskBeforeDataStart,
  pendingTargetDisplay,
  pendingTargetLabel,
  pendingTotalNote,
  seriesChartValues,
  taskDoneMissingNote,
  tokenDataNote,
} from '../../src/lib/dashboard'

describe('dashboard unknown-data helpers', () => {
  const now = Date.parse('2026-12-31T08:00:00Z')

  it('shows unknown uptime as 未知 instead of 0 seconds', () => {
    expect(formatUptime(null)).toBe('未知')
    expect(formatUptime(undefined)).toBe('未知')
    expect(formatUptime(Number.NaN)).toBe('未知')
    expect(formatUptime(0)).toBe('刚启动')
  })

  it('marks the token data start only when the selected range begins before it', () => {
    const start = '2026-12-30T00:00:00Z'
    // 24h window starts 2026-12-30T08:00Z, after the data start -> no caption
    expect(tokenDataNote(start, '24h', now)).toBe('')
    // 7d and 30d windows start before the data start -> caption with the local start time
    expect(tokenDataNote(start, '7d', now)).toContain('数据从')
    expect(tokenDataNote(start, '7d', now)).toContain('开始记录')
    expect(tokenDataNote(start, '30d', now)).toContain('开始记录')
    // "all" always reaches before any data start
    expect(tokenDataNote(start, 'all', now)).toContain('开始记录')
  })

  it('says when token recording has not started, and stays silent for an old backend', () => {
    expect(tokenDataNote(null, '7d', now)).toBe('从第一次产生用量起开始记录')
    expect(tokenDataNote(undefined, '7d', now)).toBe('')
    expect(tokenDataNote('not-a-date', '7d', now)).toBe('')
  })

  it('captions the task curve only when done tasks were left out', () => {
    expect(taskDoneMissingNote(3)).toBe('3 个 task 缺完成时间，未计入曲线')
    expect(taskDoneMissingNote(0)).toBe('')
    expect(taskDoneMissingNote(undefined)).toBe('')
  })
})

describe('dashboard formatting helpers', () => {
  it('formats token totals, uptimes and waits for humans', () => {
    expect(formatTokenTotal(0)).toBe('0')
    expect(formatTokenTotal(950)).toBe('950')
    expect(formatTokenTotal(1234)).toBe('1.23k')
    expect(formatTokenTotal(12_345)).toBe('12.3k')
    expect(formatTokenTotal(2_500_000)).toBe('2.5M')

    expect(formatUptime(0)).toBe('刚启动')
    expect(formatUptime(30)).toBe('30 秒')
    expect(formatUptime(90)).toBe('1 分钟')
    expect(formatUptime(5400)).toBe('1 小时 30 分')
    expect(formatUptime(90_000)).toBe('1 天 1 小时')

    const now = Date.parse('2026-12-31T08:00:00Z')
    expect(formatWaitDuration('2026-12-31T07:59:40Z', now)).toBe('刚刚')
    expect(formatWaitDuration('2026-12-31T07:50:00Z', now)).toBe('10 分钟')
    expect(formatWaitDuration('2026-12-31T05:00:00Z', now)).toBe('3 小时')
    expect(formatWaitDuration('2026-12-29T08:00:00Z', now)).toBe('2 天')
    expect(formatWaitDuration(undefined, now)).toBe('—')
  })

  it('maps leader statuses to labels and dots', () => {
    expect(leaderStatusLabel('busy')).toBe('工作中')
    expect(leaderStatusLabel('idle')).toBe('空闲')
    expect(leaderStatusLabel('error')).toBe('error')
    expect(leaderStatusLabel('stalled')).toBe('stalled')
    expect(leaderStatusDot('busy')).toBe('busy')
    expect(leaderStatusDot('idle')).toBe('idle')
    expect(leaderStatusDot('stalled')).toBe('stalled')
    expect(leaderStatusDot('stopped')).toBe('off')
  })

})

describe('dashboard chart geometry', () => {
  it('keeps an all-zero series flat on the baseline', () => {
    const geometry = chartGeometry([0, 0, 0], 320, 96, 10)
    expect(geometry.flat).toBe(true)
    expect(geometry.max).toBe(0)
    expect(geometry.points.map((point) => point.y)).toEqual([86, 86, 86])
  })

  it('places a single point at the horizontal centre', () => {
    const geometry = chartGeometry([5], 320, 96, 10)
    expect(geometry.flat).toBe(false)
    expect(geometry.points).toEqual([{ x: 160, y: 10 }])
  })

  it('extracts per-metric values from series points', () => {
    const points = [
      { at: 'a', issueThroughput: 1, taskThroughput: 2, token: 3 },
      { at: 'b', issueThroughput: 4, taskThroughput: 5, token: 6 },
    ]
    expect(seriesChartValues(points, 'issueThroughput')).toEqual([
      { at: 'a', value: 1 },
      { at: 'b', value: 4 },
    ])
    expect(seriesChartValues(points, 'token').map((point) => point.value)).toEqual([3, 6])
  })
})

describe('dashboard pending links and targets', () => {
  it('uses the P2b link, falls back to the request message, and keeps external links', () => {
    expect(
      dashboardPendingPath({
        kind: 'handback',
        body: '',
        link: '/rooms/r1?thread=m1',
        requestMessageId: 'm1',
        roomId: 'r1',
      }),
    ).toBe('/rooms/r1?thread=m1')

    expect(
      dashboardPendingPath({ kind: 'handback', body: '', requestMessageId: 'm1', roomId: 'r1' }),
    ).toBe('/rooms/r1#msg-m1')

    expect(
      dashboardPendingPath({ kind: 'proposal', body: '', link: 'https://example.com/x' }),
    ).toBe('https://example.com/x')

    expect(dashboardPendingPath({ kind: 'proposal', body: '' })).toBe('')
  })

  it('derives the target label from issue/task number + title fields', () => {
    expect(
      pendingTargetLabel({
        kind: 'final_rollup',
        body: '',
        issueNumber: 100,
        issueTitle: 'UI feedback',
      }),
    ).toBe('#100 UI feedback')
    expect(
      pendingTargetLabel({
        kind: 'handback',
        body: '',
        issueNumber: 100,
        issueTitle: 'UI feedback',
        taskNumber: 3,
        taskTitle: '修 bug',
      }),
    ).toBe('#100 UI feedback · task #3 修 bug')
    expect(pendingTargetLabel({ kind: 'proposal', body: '', taskNumber: 2 })).toBe('task #2')
    expect(pendingTargetLabel({ kind: 'proposal', body: '' })).toBe('')
  })

  it('flags multi-project final rollups', () => {
    expect(pendingMultiProject({ projectIds: ['p1'] })).toBe(false)
    expect(pendingMultiProject({ projectIds: ['p1', 'p2'] })).toBe(true)
    expect(pendingMultiProject({ multiProject: true })).toBe(true)
    expect(pendingMultiProject({})).toBe(false)
  })
})

describe('dashboard #229 helpers', () => {
  it('shows sleeping and stopped processes as 未运行, and only a running unknown as 未知', () => {
    expect(leaderUptimeLabel({ processState: 'sleeping', uptimeSeconds: null })).toBe('未运行')
    expect(leaderUptimeLabel({ processState: 'stopped', uptimeSeconds: 120 })).toBe('未运行')
    expect(leaderUptimeLabel({ processState: 'active', uptimeSeconds: null })).toBe('未知')
    expect(leaderUptimeLabel({ processState: null, uptimeSeconds: null })).toBe('未知')
    expect(leaderUptimeLabel({ processState: 'active', uptimeSeconds: 0 })).toBe('刚启动')
    expect(leaderUptimeHint({ processState: 'stopped', uptimeSeconds: null })).toBe('当前没有运行中的进程')
    expect(leaderUptimeUnknown({ processState: 'stopped', uptimeSeconds: null })).toBe(false)
    expect(leaderUptimeUnknown({ processState: 'active', uptimeSeconds: null })).toBe(true)
  })

  it('makes the token curve a gap before the start bucket and keeps the start bucket', () => {
    const points = [
      { at: '2026-12-31T00:00:00Z', value: 1 },
      { at: '2026-12-31T03:00:00Z', value: 2 },
      { at: '2026-12-31T06:00:00Z', value: 3 },
    ]
    // Start 04:00 lies in the 03:00 bucket: 00:00 is blank, 03:00 onwards is kept.
    expect(maskBeforeDataStart(points, '2026-12-31T04:00:00Z').map((p) => p.value)).toEqual([null, 2, 3])
    // Start exactly on a bucket keeps that bucket.
    expect(maskBeforeDataStart(points, '2026-12-31T03:00:00Z').map((p) => p.value)).toEqual([null, 2, 3])
    // Start before every bucket masks nothing.
    expect(maskBeforeDataStart(points, '2026-12-30T00:00:00Z').map((p) => p.value)).toEqual([1, 2, 3])
    // Null start blanks everything; absent (old backend) leaves it alone.
    expect(maskBeforeDataStart(points, null).map((p) => p.value)).toEqual([null, null, null])
    expect(maskBeforeDataStart(points, undefined).map((p) => p.value)).toEqual([1, 2, 3])
  })

  it('lists every issue number on multi-issue requests and gives the full label as the tooltip source', () => {
    const item = {
      kind: 'final_rollup',
      body: '',
      targets: [
        { issueId: 'i1', issueNumber: 100, issueTitle: 'UI' },
        { issueId: 'i2', issueNumber: 101, issueTitle: 'API' },
        { issueId: 'i3', issueNumber: 102 },
      ],
    }
    expect(pendingTargetDisplay(item)).toBe('#100 #101 #102')
    expect(pendingTargetLabel(item)).toBe('#100 UI · #101 API · #102')
    // A single issue keeps its title on the card.
    expect(pendingTargetDisplay({ kind: 'proposal', body: '', issueNumber: 7, issueTitle: 'X' })).toBe('#7 X')
  })

  it('states the total only when the list is shorter than the pending count', () => {
    expect(pendingTotalNote(2, 7)).toBe('共 7 条，显示最早的 2 条')
    expect(pendingTotalNote(3, 3)).toBe('')
    expect(pendingTotalNote(3, 0)).toBe('')
  })
})

describe('lead time helpers (#128 T3)', () => {
  it('formats seconds into a compact duration and uses — when there is no sample', () => {
    expect(formatLeadSeconds(null)).toBe('—')
    expect(formatLeadSeconds(undefined)).toBe('—')
    expect(formatLeadSeconds(0)).toBe('0 秒')
    expect(formatLeadSeconds(45)).toBe('45 秒')
    expect(formatLeadSeconds(600)).toBe('10 分钟')
    expect(formatLeadSeconds(3600)).toBe('1 小时')
    expect(formatLeadSeconds(4200)).toBe('1 小时 10 分')
    expect(formatLeadSeconds(129600)).toBe('1 天 12 小时')
  })

  it('maps slow item kinds to short labels', () => {
    expect(leadTimeSlowKindLabel('leadTime')).toBe('Lead time')
    expect(leadTimeSlowKindLabel('approval')).toBe('审批等待')
    expect(leadTimeSlowKindLabel('taskCycle')).toBe('Task 周期')
    expect(leadTimeSlowKindLabel('')).toBe('等待项')
  })

  it('summarizes the basis coverage counts', () => {
    expect(
      leadTimeBasisNote({
        issuesTotal: 5,
        acceptedWithClosedAt: 4,
        missingStages: 2,
        requestsDecided: 3,
        tasksTotal: 4,
        tasksWithDoneAt: 2,
        notes: [],
      }),
    ).toBe('accepted 样本 4/5 · 已裁决审批 3 · task 周期 2/4 · 缺审计 2')
    expect(
      leadTimeBasisNote({
        issuesTotal: 0,
        acceptedWithClosedAt: 0,
        missingStages: 0,
        requestsDecided: 0,
        tasksTotal: 0,
        tasksWithDoneAt: 0,
        notes: [],
      }),
    ).toBe('accepted 样本 0/0 · 已裁决审批 0 · task 周期 0/0')
  })
})
