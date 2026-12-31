import { describe, expect, it } from 'vitest'
import {
  chartGeometry,
  dashboardPendingPath,
  formatTokenTotal,
  formatUptime,
  formatWaitDuration,
  leaderStatusDot,
  leaderStatusLabel,
  pendingTargetLabel,
  seriesChartValues,
} from '../../src/lib/dashboard'

describe('dashboard formatting helpers', () => {
  it('formats token totals, uptimes and waits for humans', () => {
    expect(formatTokenTotal(0)).toBe('0')
    expect(formatTokenTotal(950)).toBe('950')
    expect(formatTokenTotal(1234)).toBe('1.23k')
    expect(formatTokenTotal(12_345)).toBe('12.3k')
    expect(formatTokenTotal(2_500_000)).toBe('2.5M')

    expect(formatUptime(0)).toBe('—')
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
})
