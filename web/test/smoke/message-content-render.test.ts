import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import type { Agent, ChatMessage } from '../../src/api/types'
import MessageItem from '../../src/components/room/MessageItem.vue'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import MessageThread from '../../src/components/ui/MessageThread.vue'
import { messageViews } from '../../src/lib/leaderView'
import { parseReference } from '../../src/lib/referenceCards'

const IMG_A = 'data:image/png;base64,AAAA'
const IMG_B = 'data:image/png;base64,BBBB'
const IMG_C = 'data:image/png;base64,CCCC'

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

function bodyParts(wrapper: VueWrapper): string[] {
  const body = wrapper.element.querySelector('.ui-message__body')
  if (!body) return []
  return Array.from(body.children).flatMap((el) => {
    if (el.matches('[data-testid="message-text"]')) return [`text:${el.textContent?.trim() ?? ''}`]
    if (el.matches('.msg-images')) return [`images:${el.querySelectorAll('[data-testid="msg-image"]').length}`]
    if (el.matches('.msg-link-group')) return [`links:${el.querySelectorAll('[data-testid="link-card"]').length}`]
    if (el.matches('[data-part]')) return [`part:${el.getAttribute('data-part')}`]
    return []
  })
}

describe('MessageContent ordered rendering', () => {
  it('renders [text, image, image, text] in order with the two images in one row', async () => {
    const wrapper = mount(MessageBubble, {
      props: {
        name: 'Leader',
        text: '',
        content: [
          '前面',
          { type: 'image', url: IMG_A },
          { type: 'image', url: IMG_B },
          '后面',
        ],
      },
    })
    await flushPromises()
    expect(bodyParts(wrapper)).toEqual(['text:前面', 'images:2', 'text:后面'])
    expect(wrapper.findAll('.msg-images')).toHaveLength(1)
    expect(wrapper.findAll('[data-testid="msg-image"] img').map((img) => img.attributes('src'))).toEqual([
      IMG_A,
      IMG_B,
    ])
  })

  it('groups consecutive link objects into one link group', async () => {
    const wrapper = mount(MessageBubble, {
      props: {
        name: 'Leader',
        text: '',
        content: [
          '看看',
          { type: 'link', url: 'https://example.com/a' },
          { type: 'link', url: 'https://example.com/b' },
          '完',
        ],
      },
    })
    await flushPromises()
    expect(bodyParts(wrapper)).toEqual(['text:看看', 'links:2', 'text:完'])
    expect(wrapper.findAll('.msg-link-group')).toHaveLength(1)
    const cards = wrapper.findAll('.msg-link-group [data-testid="link-card"]')
    expect(cards).toHaveLength(2)
    expect(cards.map((card) => card.attributes('href'))).toEqual([
      'https://example.com/a',
      'https://example.com/b',
    ])
  })

  it('keeps [image, link, image] in order as three separate groups', async () => {
    const wrapper = mount(MessageBubble, {
      props: {
        name: 'Leader',
        text: '',
        content: [
          { type: 'image', url: IMG_A },
          { type: 'link', url: 'https://example.com/mid' },
          { type: 'image', url: IMG_B },
        ],
      },
    })
    await flushPromises()
    expect(bodyParts(wrapper)).toEqual(['images:1', 'links:1', 'images:1'])
    expect(wrapper.findAll('.msg-images')).toHaveLength(2)
    expect(wrapper.findAll('[data-testid="msg-image"] img').map((img) => img.attributes('src'))).toEqual([
      IMG_A,
      IMG_B,
    ])
  })

  it('merges adjacent text segments into one Markdown block', async () => {
    const wrapper = mount(MessageBubble, {
      props: {
        name: 'Leader',
        text: '',
        content: ['第一', '第二', { type: 'image', url: IMG_A }, '第三', '第四'],
      },
    })
    await flushPromises()
    expect(bodyParts(wrapper)).toEqual(['text:第一第二', 'images:1', 'text:第三第四'])
    expect(wrapper.findAll('[data-testid="message-text"]')).toHaveLength(2)
  })

  it('keeps legacy data.images and data.ref working', async () => {
    const wrapper = mount(MessageBubble, {
      props: {
        name: 'Leader',
        text: '正文 **加粗**',
        images: [{ url: IMG_A }],
        reference: parseReference({ type: 'board', issueId: 'iss-1', pageId: 'main' }),
      },
    })
    await flushPromises()
    expect(bodyParts(wrapper)).toEqual(['text:正文 加粗', 'images:1'])
    expect(wrapper.get('[data-testid="reference-card"]').attributes('data-reference-type')).toBe('board')
    expect(wrapper.findAll('[data-testid="msg-image"]')).toHaveLength(1)
  })

  it('dedupes an image present in both content and message.images', async () => {
    const wrapper = mount(MessageBubble, {
      props: {
        name: 'Leader',
        text: '',
        content: ['看', { type: 'image', id: 'img-1', url: IMG_A }, '完'],
        images: [{ id: 'img-1', url: IMG_A }, { url: IMG_B }],
      },
    })
    await flushPromises()
    expect(wrapper.findAll('[data-testid="msg-image"] img').map((img) => img.attributes('src'))).toEqual([
      IMG_A,
      IMG_B,
    ])
    expect(bodyParts(wrapper)).toEqual(['text:看', 'images:1', 'text:完', 'images:1'])

    const sameUrl = mount(MessageBubble, {
      props: {
        name: 'Leader',
        text: '',
        content: [{ type: 'image', url: IMG_C }],
        images: [{ url: IMG_C }],
      },
    })
    await flushPromises()
    expect(sameUrl.findAll('[data-testid="msg-image"]')).toHaveLength(1)
  })

  it('renders minimal request/decision placeholders without crashing', async () => {
    const wrapper = mount(MessageBubble, {
      props: {
        name: 'Leader',
        text: '',
        content: [
          '开始',
          { type: 'request', kind: 'handback', url: '/projects/p1/issues/i1', body: '请确认' },
          { type: 'decision', request: 'm1', approve: true },
          '结束',
        ],
      },
    })
    await flushPromises()
    expect(bodyParts(wrapper)).toEqual(['text:开始', 'part:request', 'part:decision', 'text:结束'])
    const request = wrapper.get('[data-part="request"]')
    expect(request.attributes('data-request-kind')).toBe('handback')
    expect(request.text()).toContain('Handback')
    expect(request.find('button').exists()).toBe(false)
    const decision = wrapper.get('[data-part="decision"]')
    expect(decision.attributes('data-approve')).toBe('true')
    expect(decision.find('button').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('[object Object]')
  })

  it('renders content arrays in MessageItem (room messages)', async () => {
    const wrapper = mount(MessageItem, {
      props: {
        message: chat({
          content: ['房间', { type: 'image', url: IMG_A }, { type: 'link', url: 'https://example.com/room' }],
        }),
        agent,
        decisions: new Map(),
        onDecide: () => {},
        onRetrySend: () => {},
      },
    })
    await flushPromises()
    expect(bodyParts(wrapper)).toEqual(['text:房间', 'images:1', 'links:1'])
    expect(wrapper.get('[data-testid="msg-image"] img').attributes('src')).toBe(IMG_A)
  })

  it('renders content arrays in thread replies', () => {
    const wrapper = mount(MessageThread, {
      props: {
        replies: [
          {
            id: 'r1',
            name: 'Leader',
            role: 'leader',
            text: '',
            content: ['回复', { type: 'image', url: IMG_A }, { type: 'link', url: 'https://example.com/t' }],
          },
        ],
      },
    })
    const body = wrapper.get('[data-testid="thread-reply"] .thread-reply-body')
    const children = Array.from(body.element.children).flatMap((el) => {
      if (el.matches('[data-testid="thread-reply-text"]')) return [`text:${el.textContent?.trim() ?? ''}`]
      if (el.matches('.msg-images')) return ['images']
      if (el.matches('.msg-link-group')) return ['links']
      return []
    })
    expect(children).toEqual(['text:回复', 'images', 'links'])
    expect(body.get('[data-testid="msg-image"] img').attributes('src')).toBe(IMG_A)
  })

  it('renders content arrays in the compact MessageBubble branch', async () => {
    const wrapper = mount(MessageBubble, {
      props: {
        name: 'Leader',
        text: '',
        variant: 'compact',
        content: ['紧凑', { type: 'image', url: IMG_A }, { type: 'link', url: 'https://example.com/c' }],
      },
    })
    await flushPromises()
    expect(wrapper.get('[data-testid="message-item"]').classes()).toContain('discussion-msg')
    expect(wrapper.get('[data-testid="message-text"]').classes()).toContain('ui-message__text')
    expect(wrapper.get('[data-testid="message-text"]').text()).toContain('紧凑')
    expect(wrapper.find('[data-testid="msg-image"]').exists()).toBe(true)
    expect(wrapper.find('.msg-link-group [data-testid="link-card"]').exists()).toBe(true)
  })
})

describe('content array mapping through view models', () => {
  it('passes content through messageViews to top-level messages and thread replies', () => {
    const content = ['看', { type: 'image', url: IMG_A }, { type: 'link', url: '/projects/p1/issues/i1' }]
    const views = messageViews(
      [
        chat({ id: 'root', seq: 1, content: ['根消息'] }),
        chat({ id: 'reply', seq: 2, threadRootId: 'root', content }),
      ],
      { leaderId: 'leader-1', leaderName: 'Leader' },
    )
    expect(views.top).toHaveLength(1)
    expect(views.top[0]?.content).toEqual(['根消息'])
    expect(views.top[0]?.replies?.[0]?.content).toEqual(content)
  })
})
