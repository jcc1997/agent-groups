import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import type { ThreadReplyView } from '../../src/types'

function reply(overrides: Partial<ThreadReplyView> & Pick<ThreadReplyView, 'id' | 'name'>): ThreadReplyView {
  return { from: 'leader', text: '', ...overrides }
}

function repliesFrom(names: string[]): ThreadReplyView[] {
  return names.map((name, index) => reply({ id: `r${index}`, name, at: `15:4${index}`, text: '回复' }))
}

function ruleBodies(css: string, selector: string): string[] {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  // Anchor to a selector that starts its own rule line so a compound rule such
  // as `.msg > .ui-message__body > .msg-thread-summary` is not mistaken for the
  // bare `.msg-thread-summary` rule.
  const re = new RegExp(`(?:^|\\n)\\s*${escaped}\\s*\\{([^}]*)\\}`, 'g')
  return [...css.matchAll(re)].map((match) => match[1] ?? '')
}

function ruleBody(css: string, selector: string): string {
  return ruleBodies(css, selector).join('\n')
}

function mountSummary(names: string[]) {
  return mount(MessageBubble, {
    props: {
      messageId: 'root',
      name: '小周',
      text: '根消息',
      content: ['根消息'],
      threadEnabled: true,
      replies: repliesFrom(names),
      onReply: vi.fn(),
      onOpenThread: vi.fn(),
    },
  })
}

describe('thread-summary wrapping', () => {
  it('lets the summary text wrap and break long mixed CJK/Latin tokens', () => {
    const css = readFileSync(resolve(process.cwd(), 'src/styles/thread.css'), 'utf8')

    const textRule = ruleBody(css, '.thread-summary-text')
    expect(textRule).toMatch(/white-space:\s*normal/)
    expect(textRule).toMatch(/overflow-wrap:\s*anywhere/)
    expect(textRule).toMatch(/min-width:\s*0/)

    // The row itself stays inside the message measure and can shrink below its content.
    const rowRule = ruleBody(css, '.msg-thread-summary')
    expect(rowRule).toMatch(/display:\s*inline-flex/)
    expect(rowRule).toMatch(/min-width:\s*0/)
    const constrained = ruleBody(css, '.msg > .ui-message__body > .msg-thread-summary')
    expect(constrained).toMatch(/max-width:\s*var\(--message-max\)/)
  })

  it('renders a long mixed CJK/Latin summary without changing the row structure', () => {
    const wrapper = mountSummary([
      '超长中文名字甲乙丙丁戊己庚辛',
      'SuperLongEnglishNameWithoutAnyBreakOpportunity',
      'another-long-replier-name-abcdefghijklmnopqrstuvwxyz',
    ])

    const summary = wrapper.get('[data-testid="thread-summary"]')
    expect(summary.element.tagName).toBe('BUTTON')
    expect(summary.classes()).toContain('msg-thread-summary')

    const text = summary.get('[data-testid="thread-summary-text"]')
    expect(text.classes()).toContain('thread-summary-text')
    expect(text.text()).toContain('SuperLongEnglishNameWithoutAnyBreakOpportunity')

    // Avatars and chevron stay attached to the same row as the wrapping text span.
    expect(summary.find('.thread-summary-avatars').exists()).toBe(true)
    expect(summary.find('.thread-summary-chevron').exists()).toBe(true)
  })

  it('keeps a short summary as the compact single-row copy', () => {
    const wrapper = mountSummary(['小周'])

    const summary = wrapper.get('[data-testid="thread-summary"]')
    expect(summary.text()).toContain('1 条回复')
    expect(summary.text()).toContain('小周')
    expect(summary.find('[data-testid="thread-summary-text"]').text()).toContain('小周 回复过')

    // Short rows are not forced to wrap by the base text rule.
    const css = readFileSync(resolve(process.cwd(), 'src/styles/thread.css'), 'utf8')
    expect(ruleBody(css, '.thread-summary-text')).not.toMatch(/white-space:\s*nowrap/)
  })
})
