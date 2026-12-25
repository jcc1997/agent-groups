import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import MessageThread from '../../src/components/ui/MessageThread.vue'
import ThreadPanel from '../../src/components/ui/ThreadPanel.vue'
import type { ChatMessage } from '../../src/api/types'
import { messageViews } from '../../src/lib/leaderView'

function chat(overrides: Partial<ChatMessage> & Pick<ChatMessage, 'id'>): ChatMessage {
  return {
    seq: 1,
    author: 'leader-1',
    authorKind: 'leader',
    kind: 'text',
    content: [],
    data: {},
    ...overrides,
  }
}

describe('MessageThread markdown rendering', () => {
  it('renders lists, emphasis, inline code, fenced code and safe links in replies', () => {
    const text = [
      '**加粗** 与 *斜体* 和 `行内`',
      '',
      '- 甲',
      '- 乙',
      '',
      '1. 一',
      '2. 二',
      '',
      '```ts',
      'const x = 1',
      '```',
      '',
      '[链接](https://example.com/docs)',
    ].join('\n')
    const wrapper = mount(MessageThread, {
      props: { replies: [{ id: 'r1', name: 'Leader', text }] },
    })
    const body = wrapper.get('[data-testid="thread-reply-text"]')

    expect(body.get('strong').text()).toBe('加粗')
    expect(body.get('em').text()).toBe('斜体')
    expect(body.get('code').text()).toBe('行内')
    expect(body.findAll('ul li').map((item) => item.text())).toEqual(['甲', '乙'])
    expect(body.findAll('ol li').map((item) => item.text())).toEqual(['一', '二'])
    expect(body.get('pre code').text()).toBe('const x = 1')
    expect(body.get('a').attributes('href')).toBe('https://example.com/docs')
    expect(body.get('a').attributes('target')).toBe('_blank')
    expect(body.get('a').attributes('rel')).toBe('noopener noreferrer')
  })

  it('keeps old plain-text thread replies readable with their line breaks', () => {
    const wrapper = mount(MessageThread, {
      props: { replies: [{ id: 'r1', name: 'Leader', text: '旧回复第一行\n第二行' }] },
    })
    const body = wrapper.get('[data-testid="thread-reply-text"]')
    expect(body.findAll('br')).toHaveLength(1)
    expect(body.find('strong').exists()).toBe(false)
    expect(body.text()).toContain('旧回复第一行')
    expect(body.text()).toContain('第二行')
  })

  it('escapes malicious HTML/scripts and drops dangerous links', () => {
    const text = [
      '<script>window.__threadXss = 1</script>',
      '<img src=x onerror="window.__threadXss = 2">',
      '[bad](javascript:alert(1)) [data](data:text/html;base64,PHNjcmlwdD4=)',
      '[ok](https://example.com/safe)',
    ].join('\n')
    const wrapper = mount(MessageThread, {
      props: { replies: [{ id: 'r1', name: 'Leader', text }] },
    })
    const body = wrapper.get('[data-testid="thread-reply-text"]')

    expect(body.find('script').exists()).toBe(false)
    expect(body.find('img').exists()).toBe(false)
    expect(body.findAll('a')).toHaveLength(1)
    expect(body.get('a').attributes('href')).toBe('https://example.com/safe')
    expect(body.text()).toContain('<script>window.__threadXss = 1</script>')
    expect(body.find('[onerror]').exists()).toBe(false)
  })

  it('renders markdown for thread replies attached from historical message pages inside the side panel', async () => {
    const views = messageViews(
      [
        chat({ id: 'root', seq: 1, content: ['根消息'] }),
        chat({
          id: 'reply',
          seq: 2,
          author: 'boss',
          authorKind: 'boss',
          authorName: '你',
          threadRootId: 'root',
          content: ['**结论**\n\n- 一\n- 二\n\n`code`\n\n[链接](https://example.com)'],
        }),
      ],
      { leaderId: 'leader-1', leaderName: 'Leader' },
    )
    const root = views.top[0]!
    expect(root.replies).toHaveLength(1)
    // History stays raw in the model; rendering happens only in the thread view.
    expect(root.replies?.[0]?.text).toContain('**结论**')

    const wrapper = mount(ThreadPanel, {
      props: {
        root,
        replies: root.replies ?? [],
        draftKey: 'room:r:thread:root',
        draft: { html: '', images: [], reference: null },
        onClose: () => {},
        onSend: () => null,
        onUpdateDraftHtml: () => {},
        onUpdateDraftState: () => {},
      },
    })
    expect(wrapper.get('[data-testid="thread-root-text"]').text()).toContain('根消息')
    const body = wrapper.get('[data-testid="thread-reply-text"]')
    expect(body.get('strong').text()).toBe('结论')
    expect(body.findAll('ul li').map((item) => item.text())).toEqual(['一', '二'])
    expect(body.get('code').text()).toBe('code')
    expect(body.get('a').attributes('href')).toBe('https://example.com')
    // Replies inside the panel cannot open nested threads.
    expect(wrapper.find('[data-testid="message-reply"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="thread-summary"]').exists()).toBe(false)
  })
})
