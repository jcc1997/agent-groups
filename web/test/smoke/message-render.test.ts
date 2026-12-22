import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import MessageItem from '../../src/components/room/MessageItem.vue'
import type { Agent, ChatMessage } from '../../src/api/types'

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
    text: '',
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
        message: chat({ text: '第一行\n第二行\n\n**粗**\n\n- 一' }),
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

  it('leaves card-kind messages to their card components', () => {
    const wrapper = mount(MessageItem, {
      props: {
        message: chat({ kind: 'notice', text: '通知正文' }),
        agent,
        decisions: new Map(),
        onDecide: () => {},
        onRetrySend: () => {},
      },
    })
    expect(wrapper.find('[data-testid="message-text"]').exists()).toBe(false)
  })
})
