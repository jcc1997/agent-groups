import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import MessageItem from '../../src/components/room/MessageItem.vue'
import type { Agent, ChatMessage } from '../../src/api/types'
import { parseReference } from '../../src/lib/referenceCards'

/** A realistic long report: every block the boss reads in one message. */
const LONG_REPORT = [
  '# 周报：聊天阅读体验',
  '',
  '## 结论',
  '',
  '**核心结论**：长汇报已可读，*剩余风险* 很低。',
  '',
  '### 证据',
  '',
  '- 单测通过',
  '- 类型检查通过',
  '',
  '1. 第一步',
  '2. 第二步',
  '',
  '> 引用一句说明。',
  '',
  '| 指标 | 数值 | 说明 |',
  '| --- | ---: | --- |',
  '| 单测 | 232 | 全部通过 |',
  '| 类型 | 0 | `vue-tsc` 无错误 |',
  '',
  '```ts',
  `const longName = "${'x'.repeat(120)}"`,
  '```',
  '',
  `行内 \`code\` 与 [长链接](https://example.com/${'a'.repeat(120)})`,
  '',
  `裸链接 https://example.com/${'b'.repeat(120)}`,
].join('\n')

const agent: Agent = {
  id: 'leader-1',
  name: 'Leader',
  role: 'leader',
  runtime: 'fake',
  status: 'idle',
  statusRaw: 'idle',
}

function chat(overrides: Partial<ChatMessage> = {}): ChatMessage {
  return {
    id: 'm1',
    seq: 1,
    author: 'leader-1',
    kind: 'text',
    content: [],
    data: {},
    ...overrides,
  }
}

describe('MessageBubble markdown rendering', () => {
  it('renders line breaks, emphasis, lists, code and safe links from raw text', () => {
    const text = [
      '第一行',
      '**加粗** 与 *斜体* 和 `行内`',
      '',
      '- 一',
      '- 二',
      '',
      '```',
      'const x = 1',
      '```',
      '',
      '[链接](https://example.com)',
    ].join('\n')
    const wrapper = mount(MessageBubble, { props: { name: 'Leader', text } })
    const body = wrapper.get('[data-testid="message-text"]')

    expect(body.findAll('br').length).toBeGreaterThan(0)
    expect(body.get('strong').text()).toBe('加粗')
    expect(body.get('em').text()).toBe('斜体')
    expect(body.get('code').text()).toBe('行内')
    expect(body.findAll('ul li').map((item) => item.text())).toEqual(['一', '二'])
    expect(body.get('pre code').text()).toBe('const x = 1')
    expect(body.get('a').attributes('href')).toBe('https://example.com')
  })

  it('escapes XSS payloads and drops javascript: links', () => {
    const wrapper = mount(MessageBubble, {
      props: {
        name: 'Leader',
        text: '<script>alert(1)</script>\n<img src=x onerror=alert(1)>\n[bad](javascript:alert(1))',
      },
    })
    expect(wrapper.find('script').exists()).toBe(false)
    expect(wrapper.get('[data-testid="message-text"]').find('img').exists()).toBe(false)
    expect(wrapper.find('a').exists()).toBe(false)
    expect(wrapper.get('[data-testid="message-text"]').text()).toContain('<script>alert(1)</script>')
  })

  it('renders a full long report: headings, emphasis, lists, table, code and links', () => {
    const wrapper = mount(MessageBubble, { props: { name: 'Leader', text: LONG_REPORT } })
    const body = wrapper.get('[data-testid="message-text"]')

    expect(body.get('h1').text()).toContain('周报')
    expect(body.get('h2').text()).toBe('结论')
    expect(body.get('h3').text()).toBe('证据')
    expect(body.get('strong').text()).toContain('核心结论')
    expect(body.get('em').text()).toBe('剩余风险')
    expect(body.findAll('ul li')).toHaveLength(2)
    expect(body.findAll('ol li')).toHaveLength(2)
    expect(body.get('blockquote').text()).toContain('引用一句')
    expect(body.get('pre code').text()).toContain('longName')

    // Tables render as a real table inside the horizontal-scroll wrapper, so
    // the bubble stays narrow on a phone instead of stretching to the table.
    const table = body.get('.md-table')
    expect(table.element.tagName).toBe('DIV')
    expect(table.get('table').exists()).toBe(true)
    expect(table.findAll('tbody tr')).toHaveLength(2)
    expect(table.get('th.md-align-right').text()).toBe('数值')

    const anchors = body.findAll('a')
    expect(anchors).toHaveLength(2)
    expect(anchors[0]!.text()).toBe('长链接')
    expect(anchors[0]!.attributes('href')).toBe(`https://example.com/${'a'.repeat(120)}`)
    // The bare URL on the last line is auto-linked too.
    expect(anchors[1]!.text()).toBe(`https://example.com/${'b'.repeat(120)}`)
    expect(anchors[1]!.attributes('href')).toBe(`https://example.com/${'b'.repeat(120)}`)
    for (const anchor of anchors) {
      expect(anchor.attributes('target')).toBe('_blank')
      expect(anchor.attributes('rel')).toBe('noopener noreferrer')
    }
  })

  it('keeps a reference card next to rendered Markdown', () => {
    const wrapper = mount(MessageBubble, {
      props: {
        name: 'Leader',
        text: '**结论**\n\n| a | b |\n| - | - |\n| 1 | 2 |',
        reference: parseReference({
          type: 'board',
          issueId: 'iss-1',
          pageId: 'main',
          label: '决议',
        }),
      },
    })
    const body = wrapper.get('[data-testid="message-text"]')
    expect(body.get('strong').text()).toBe('结论')
    expect(body.get('.md-table table').exists()).toBe(true)
    expect(wrapper.get('[data-testid="reference-card"]').attributes('data-reference-type')).toBe('board')
  })

  it('keeps old plain-text messages readable with their line breaks', () => {
    const wrapper = mount(MessageBubble, { props: { name: 'Leader', text: '第一行\n第二行\n第三行' } })
    const body = wrapper.get('[data-testid="message-text"]')
    expect(body.findAll('br')).toHaveLength(2)
    expect(body.find('strong').exists()).toBe(false)
    expect(body.find('.md-table').exists()).toBe(false)
    expect(body.text()).toContain('第一行')
    expect(body.text()).toContain('第三行')
  })

  it('keeps text and images side by side', () => {
    const wrapper = mount(MessageBubble, {
      props: {
        name: 'Leader',
        text: '说明 **加粗**',
        images: [{ url: 'data:image/png;base64,AAAA' }],
      },
    })
    expect(wrapper.get('[data-testid="message-text"] strong').text()).toBe('加粗')
    expect(wrapper.get('[data-testid="msg-image"] img').attributes('src')).toBe('data:image/png;base64,AAAA')
  })
})

describe('MessageItem markdown rendering', () => {
  it('renders text-kind messages through the shared renderer', () => {
    const wrapper = mount(MessageItem, {
      props: {
        message: chat({ content: ['第一行\n第二行\n\n**粗**\n\n- 一'] }),
        agent,
        decisions: new Map(),
        onDecide: () => {},
        onRetrySend: () => {},
      },
    })
    const body = wrapper.get('[data-testid="message-text"]')
    expect(body.find('br').exists()).toBe(true)
    expect(body.get('strong').text()).toBe('粗')
    expect(body.findAll('ul li')).toHaveLength(1)
  })

  it('renders tables in direct-room messages through the shared renderer', () => {
    const wrapper = mount(MessageItem, {
      props: {
        message: chat({ content: ['| a | b |\n| - | - |\n| 1 | 2 |'] }),
        agent,
        decisions: new Map(),
        onDecide: () => {},
        onRetrySend: () => {},
      },
    })
    const body = wrapper.get('[data-testid="message-text"]')
    expect(body.get('.md-table table').exists()).toBe(true)
    expect(body.findAll('tbody td').map((cell) => cell.text())).toEqual(['1', '2'])
  })

  it('leaves card-kind messages to their card components', () => {
    const wrapper = mount(MessageItem, {
      props: {
        message: chat({ kind: 'notice', content: ['通知正文'] }),
        agent,
        decisions: new Map(),
        onDecide: () => {},
        onRetrySend: () => {},
      },
    })
    expect(wrapper.find('[data-testid="message-text"]').exists()).toBe(false)
  })
})
