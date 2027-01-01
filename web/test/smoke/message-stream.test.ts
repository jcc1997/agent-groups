import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { LeaderMessage } from '../../src/lib/leaderView'
import BossConversation from '../../src/components/BossConversation.vue'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import { formatFullDateTime, formatMessageDayLabel } from '../../src/lib/format'
import {
  buildMessageStream,
  estimateMessageLines,
  MESSAGE_COLLAPSE_LINES,
  type MessageStreamSource,
} from '../../src/lib/messageStream'
import type { CoS } from '../../src/types'

function localIso(
  year: number,
  month: number,
  day: number,
  hour: number,
  minute: number,
  second = 0,
): string {
  return new Date(year, month - 1, day, hour, minute, second).toISOString()
}

const NOW = new Date(2026, 11, 28, 12, 0, 0)

function source(id: string, overrides: Partial<MessageStreamSource> = {}): MessageStreamSource {
  return {
    id,
    name: '小周',
    from: 'leader',
    authorId: 'leader-1',
    ...overrides,
  }
}

function longText(lines = MESSAGE_COLLAPSE_LINES + 4): string {
  return Array.from({ length: lines }, (_, index) => `第 ${index + 1} 行`).join('\n')
}

describe('message day labels and full timestamps', () => {
  it('formats 今天 / 昨天 / same-year / cross-year day labels', () => {
    expect(formatMessageDayLabel(localIso(2026, 12, 28, 9, 0), NOW)).toBe('今天')
    expect(formatMessageDayLabel(localIso(2026, 12, 27, 23, 0), NOW)).toBe('昨天')
    expect(formatMessageDayLabel(localIso(2026, 12, 20, 9, 0), NOW)).toBe('12月20日')
    expect(formatMessageDayLabel(localIso(2025, 12, 20, 9, 0), NOW)).toBe('2025年12月20日')
    expect(formatMessageDayLabel('', NOW)).toBe('')
    expect(formatMessageDayLabel('not-a-date', NOW)).toBe('')
  })

  it('formats a full local date and time for the time tooltip', () => {
    expect(formatFullDateTime(localIso(2026, 12, 27, 15, 38))).toBe('2026-12-27 15:38')
    expect(formatFullDateTime('')).toBe('')
    expect(formatFullDateTime('not-a-date')).toBe('not-a-date')
  })
})

describe('message stream grouping (5-minute same-author groups and day separators)', () => {
  it('groups same-author messages within 5 minutes and only labels the first day', () => {
    const entries = buildMessageStream(
      [
        source('a1', { ts: localIso(2026, 12, 28, 10, 0) }),
        source('a2', { ts: localIso(2026, 12, 28, 10, 4, 59) }),
      ],
      { now: NOW },
    )
    expect(entries.map((entry) => entry.showHeader)).toEqual([true, false])
    expect(entries.map((entry) => entry.continuation)).toEqual([false, true])
    expect(entries.map((entry) => entry.groupId)).toEqual(['a1', 'a1'])
    expect(entries.map((entry) => entry.dateLabel)).toEqual(['今天', ''])
    expect(entries.map((entry) => entry.isLatest)).toEqual([false, true])
  })

  it('starts a new group after more than 5 minutes and measures from the previous message', () => {
    const entries = buildMessageStream(
      [
        source('a1', { ts: localIso(2026, 12, 28, 10, 0) }),
        source('a2', { ts: localIso(2026, 12, 28, 10, 4) }),
        source('a3', { ts: localIso(2026, 12, 28, 10, 8) }),
        source('a4', { ts: localIso(2026, 12, 28, 10, 13, 1) }),
      ],
      { now: NOW },
    )
    expect(entries.map((entry) => entry.showHeader)).toEqual([true, false, false, true])
    expect(entries.map((entry) => entry.groupId)).toEqual(['a1', 'a1', 'a1', 'a4'])
  })

  it('treats exactly 5 minutes as inside the group window', () => {
    const entries = buildMessageStream(
      [
        source('a1', { ts: localIso(2026, 12, 28, 10, 0) }),
        source('a2', { ts: localIso(2026, 12, 28, 10, 5, 0) }),
      ],
      { now: NOW },
    )
    expect(entries.map((entry) => entry.showHeader)).toEqual([true, false])
    expect(entries.map((entry) => entry.continuation)).toEqual([false, true])
  })

  it('starts a new group when someone else speaks between two messages', () => {
    const entries = buildMessageStream(
      [
        source('a1', { ts: localIso(2026, 12, 28, 10, 0) }),
        source('b1', { name: '阿牛', authorId: 'leader-2', ts: localIso(2026, 12, 28, 10, 1) }),
        source('a2', { ts: localIso(2026, 12, 28, 10, 2) }),
      ],
      { now: NOW },
    )
    expect(entries.map((entry) => entry.showHeader)).toEqual([true, true, true])
    expect(entries.map((entry) => entry.continuation)).toEqual([false, false, false])
    expect(new Set(entries.map((entry) => entry.groupId)).size).toBe(3)
  })

  it('breaks the group and adds a date separator across midnight, even within 5 minutes', () => {
    const entries = buildMessageStream(
      [
        source('a1', { ts: localIso(2026, 12, 27, 23, 58) }),
        source('a2', { ts: localIso(2026, 12, 28, 0, 1) }),
        source('a3', { ts: localIso(2026, 12, 28, 0, 2) }),
      ],
      { now: NOW },
    )
    expect(entries.map((entry) => entry.showHeader)).toEqual([true, true, false])
    expect(entries.map((entry) => entry.dateLabel)).toEqual(['昨天', '今天', ''])
    expect(entries.map((entry) => entry.groupId)).toEqual(['a1', 'a2', 'a2'])
  })

  it('breaks the group after a message with a thread', () => {
    const entries = buildMessageStream(
      [
        source('a1', { ts: localIso(2026, 12, 28, 10, 0) }),
        source('a2', { ts: localIso(2026, 12, 28, 10, 1) }),
        source('a3', { ts: localIso(2026, 12, 28, 10, 2) }),
      ],
      {
        now: NOW,
        hasThread: (message) => message.id === 'a1',
      },
    )
    expect(entries.map((entry) => entry.showHeader)).toEqual([true, true, false])
    expect(entries.map((entry) => entry.continuation)).toEqual([false, false, true])
    expect(entries.map((entry) => entry.groupId)).toEqual(['a1', 'a2', 'a2'])
  })

  it('does not group messages without a valid timestamp and never groups system messages', () => {
    const untimed = buildMessageStream([source('a1'), source('a2')], { now: NOW })
    expect(untimed.map((entry) => entry.showHeader)).toEqual([true, true])
    expect(untimed.map((entry) => entry.dateLabel)).toEqual(['', ''])

    const system = buildMessageStream(
      [
        source('s1', { from: 'system', name: '系统', ts: localIso(2026, 12, 28, 10, 0) }),
        source('s2', { from: 'system', name: '系统', ts: localIso(2026, 12, 28, 10, 1) }),
      ],
      { now: NOW },
    )
    expect(system.map((entry) => entry.showHeader)).toEqual([true, true])
    expect(system.map((entry) => entry.groupId)).toEqual(['s1', 's2'])
  })
})

describe('long message line estimation', () => {
  it('uses the ~20 line threshold and counts wrapped lines', () => {
    expect(MESSAGE_COLLAPSE_LINES).toBe(20)
    expect(estimateMessageLines(longText(20))).toBe(20)
    expect(estimateMessageLines(longText(21))).toBe(21)
    expect(estimateMessageLines('x'.repeat(300))).toBeGreaterThan(1)
  })
})

describe('MessageBubble stream rendering', () => {
  it('shows the full local date in the time tooltip', () => {
    const ts = localIso(2026, 12, 27, 15, 38)
    const wrapper = mount(MessageBubble, {
      props: { name: '小周', text: '按钮放底部', at: '15:38', ts },
    })
    const time = wrapper.get('.msg-time')
    expect(time.text()).toBe('15:38')
    expect(time.attributes('title')).toBe('2026-12-27 15:38')
  })

  it('collapses a long non-latest message with 展开全文 and 收起', async () => {
    const wrapper = mount(MessageBubble, {
      props: { name: '小周', text: longText(), isLatest: false },
    })
    expect(wrapper.find('.msg-collapse').exists()).toBe(true)
    expect(wrapper.get('.msg-collapse').classes()).toContain('is-collapsed')
    const toggle = wrapper.get('[data-testid="message-collapse-toggle"]')
    expect(toggle.text()).toBe('展开全文')
    await toggle.trigger('click')
    expect(wrapper.get('.msg-collapse').classes()).not.toContain('is-collapsed')
    expect(wrapper.get('[data-testid="message-collapse-toggle"]').text()).toBe('收起')
    await wrapper.get('[data-testid="message-collapse-toggle"]').trigger('click')
    expect(wrapper.get('.msg-collapse').classes()).toContain('is-collapsed')
    expect(wrapper.get('[data-testid="message-collapse-toggle"]').text()).toBe('展开全文')
  })

  it('never collapses the latest long message', () => {
    const wrapper = mount(MessageBubble, {
      props: { name: '小周', text: longText(), isLatest: true },
    })
    expect(wrapper.find('.msg-collapse').exists()).toBe(false)
    expect(wrapper.find('[data-testid="message-collapse-toggle"]').exists()).toBe(false)
  })

  it('keeps the expand control and removes the collapse clip once expanded (#001)', async () => {
    const wrapper = mount(MessageBubble, {
      props: { name: '小周', text: longText(), isLatest: false },
    })
    // Collapsed: clipped state + visible 展开全文 control with aria-expanded=false.
    expect(wrapper.get('.msg-collapse').classes()).toContain('is-collapsed')
    const toggle = wrapper.get('[data-testid="message-collapse-toggle"]')
    expect(toggle.text()).toBe('展开全文')
    expect(toggle.attributes('aria-expanded')).toBe('false')

    // Expanded: the collapse clip/mask/overlay only target .is-collapsed, so
    // dropping the class unclips the message; the control flips to 收起.
    await toggle.trigger('click')
    expect(wrapper.get('.msg-collapse').classes()).not.toContain('is-collapsed')
    const expandedToggle = wrapper.get('[data-testid="message-collapse-toggle"]')
    expect(expandedToggle.text()).toBe('收起')
    expect(expandedToggle.attributes('aria-expanded')).toBe('true')
  })

  it('does not collapse short messages or mark them as continuations', () => {
    const wrapper = mount(MessageBubble, {
      props: { name: '小周', text: '短消息', isLatest: false },
    })
    expect(wrapper.find('.msg-collapse').exists()).toBe(false)
    expect(wrapper.find('[data-testid="message-collapse-toggle"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="message-item"]').classes()).not.toContain('is-continuation')
  })

  it('marks grouped continuation messages with their group id', () => {
    const wrapper = mount(MessageBubble, {
      props: {
        name: '小周',
        text: '接着说',
        at: '15:39',
        showHeader: false,
        groupId: 'm1',
      },
    })
    const article = wrapper.get('[data-testid="message-item"]')
    expect(article.classes()).toContain('is-continuation')
    expect(article.attributes('data-continuation')).toBe('true')
    expect(article.attributes('data-group-id')).toBe('m1')
  })
})

describe('Boss conversation message stream wiring', () => {
  const cos: CoS = {
    id: 'cos-1',
    name: 'CoS',
    runtime: 'dsh',
    skills: [],
    status: 'idle',
    messages: [],
  }

  it('renders day separators, continuations, tooltips and collapse state from the timeline', () => {
    const dayOne = localIso(2026, 12, 27, 10, 0)
    const dayTwo = localIso(2026, 12, 28, 9, 0)
    const messages: LeaderMessage[] = [
      { id: 'm1', from: 'cos', name: 'CoS', text: longText(), ts: dayOne, seq: 1 },
      { id: 'm2', from: 'cos', name: 'CoS', text: '接着说', ts: localIso(2026, 12, 27, 10, 2), seq: 2 },
      { id: 'm3', from: 'cos', name: 'CoS', text: longText(), ts: dayTwo, seq: 3 },
      { id: 'm4', from: 'boss', name: '你', text: longText(), ts: localIso(2026, 12, 28, 9, 1), seq: 4 },
    ]
    const wrapper = mount(BossConversation, {
      props: { cos, roomId: 'room-boss', messages, onSend: vi.fn() },
    })
    const dividers = wrapper.findAll('[data-testid="message-date-divider"]')
    expect(dividers.map((divider) => divider.text())).toEqual([
      formatMessageDayLabel(dayOne),
      formatMessageDayLabel(dayTwo),
    ])
    expect(wrapper.get('[data-message-id="m1"]').classes()).not.toContain('is-continuation')
    expect(wrapper.get('[data-message-id="m2"]').classes()).toContain('is-continuation')
    expect(wrapper.get('[data-message-id="m3"]').classes()).not.toContain('is-continuation')
    expect(wrapper.get('[data-message-id="m1"] .msg-collapse').classes()).toContain('is-collapsed')
    expect(wrapper.get('[data-message-id="m3"] .msg-collapse').classes()).toContain('is-collapsed')
    expect(wrapper.find('[data-message-id="m4"] .msg-collapse').exists()).toBe(false)
    for (const message of messages) {
      expect(wrapper.get(`[data-message-id="${message.id}"] .msg-time`).attributes('title')).toBe(
        formatFullDateTime(message.ts),
      )
    }
  })
})
