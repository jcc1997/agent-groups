import { defineComponent, h } from 'vue'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { ChatMessage } from '../../src/api/types'
import MessageCard from '../../src/components/MessageCard.vue'
import AcceptanceCard from '../../src/components/room/AcceptanceCard.vue'
import ApprovalCard from '../../src/components/room/ApprovalCard.vue'
import NoticeCard from '../../src/components/room/NoticeCard.vue'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import { renderInlineMarkdown } from '../../src/lib/markdown'

function parse(html: string): Document {
  return new DOMParser().parseFromString(html, 'text/html')
}

describe('renderInlineMarkdown (message card titles)', () => {
  it('renders bold, italic, inline code and whitelisted links without block wrappers', () => {
    const html = renderInlineMarkdown(
      '修复 **卡片标题** 的 `code` *斜体* [文档](https://example.com/docs) [邮件](mailto:a@b.c) [锚点](#top) [房间](/rooms/1)',
    )
    expect(html).toContain('<strong>卡片标题</strong>')
    expect(html).toContain('<code>code</code>')
    expect(html).toContain('<em>斜体</em>')
    expect(html).toContain(
      '<a href="https://example.com/docs" target="_blank" rel="noopener noreferrer">文档</a>',
    )
    expect(html).toContain('href="mailto:a@b.c"')
    expect(html).toContain('href="#top"')
    expect(html).toContain('href="/rooms/1"')
    expect(html).not.toMatch(/<(p|h[1-6]|ul|ol|li|blockquote|pre|table|hr)\b/)
  })

  it('keeps block Markdown literal so a card title never breaks into blocks', () => {
    const source = '# 标题\n- 列表项\n1. 有序项\n> 引用\n| a | b |\n| --- | --- |\n```js\nconst x = 1\n```'
    const html = renderInlineMarkdown(source)
    expect(html).not.toMatch(/<(p|h[1-6]|ul|ol|li|blockquote|pre|table|hr)\b/)
    const doc = parse(html)
    expect(doc.body.textContent).toContain('# 标题')
    expect(doc.body.textContent).toContain('- 列表项')
    expect(doc.body.textContent).toContain('1. 有序项')
    expect(doc.body.textContent).toContain('> 引用')
    expect(doc.body.textContent).toContain('| a | b |')
    // Triple-backtick fences stay inline code; no <pre> block is created.
    expect(doc.body.querySelector('pre')).toBeNull()
    expect(doc.body.querySelector('code')?.textContent).toContain('const x = 1')
  })

  it('keeps legacy plain-text titles unchanged', () => {
    expect(renderInlineMarkdown('验收：登录页修复')).toBe('验收：登录页修复')
    expect(renderInlineMarkdown('')).toBe('')
    expect(renderInlineMarkdown(null)).toBe('')
    expect(renderInlineMarkdown(undefined)).toBe('')
  })

  it('escapes HTML/script payloads before applying emphasis', () => {
    const html = renderInlineMarkdown(
      '**<script>alert(1)</script>** <img src=x onerror="alert(2)"> <b onclick="alert(3)">x</b>',
    )
    expect(html).toContain('&lt;script&gt;')
    expect(html).toContain('&lt;img')
    const doc = parse(html)
    expect(doc.querySelector('script')).toBeNull()
    expect(doc.querySelector('img')).toBeNull()
    expect(doc.querySelector('b')).toBeNull()
    expect(doc.querySelector('[onerror]')).toBeNull()
    expect(doc.querySelector('[onclick]')).toBeNull()
    expect(doc.querySelector('strong')?.textContent).toContain('<script>alert(1)</script>')
  })

  it('drops dangerous link targets instead of rendering anchors', () => {
    for (const source of [
      '[x](javascript:alert(1))',
      '[x](JavaScript:alert)',
      '[x](data:text/html;base64,PHNjcmlwdD4=)',
      '[x](vbscript:msgbox)',
      '[x](//evil.example)',
    ]) {
      const html = renderInlineMarkdown(source)
      expect(html, source).not.toContain('<a')
      expect(parse(html).querySelector('a'), source).toBeNull()
    }
  })

  it('does not let a link target inject attributes', () => {
    const doc = parse(renderInlineMarkdown('[x](https://example.com/"onmouseover="alert(1))'))
    const anchor = doc.querySelector('a')
    expect(anchor).not.toBeNull()
    expect(anchor?.getAttribute('onmouseover')).toBeNull()
    expect(anchor?.getAttribute('href')?.startsWith('https://example.com/')).toBe(true)
  })

  it('keeps Markdown syntax inside inline code literal', () => {
    const html = renderInlineMarkdown('`**not bold** [x](https://example.com)`')
    const doc = parse(html)
    expect(doc.querySelector('strong')).toBeNull()
    expect(doc.querySelector('a')).toBeNull()
    expect(doc.querySelector('code')?.textContent).toBe('**not bold** [x](https://example.com)')
  })
})

describe('message card title components', () => {
  it('MessageCard approval renders inline Markdown and keeps decide actions working', async () => {
    const onDecide = vi.fn()
    const wrapper = mount(MessageCard, {
      props: {
        card: {
          kind: 'approval',
          id: 'card_approval',
          title: '审批 **紧急修复** `npm test` <img src=x onerror=alert(1)>',
          why: '说明',
          risk: '低',
          status: 'pending',
        },
        onDecide,
      },
    })
    const title = wrapper.get('[data-testid="approval-card"] .msg-card-title')
    expect(title.find('strong').text()).toBe('紧急修复')
    expect(title.find('code').text()).toBe('npm test')
    expect(title.find('img').exists()).toBe(false)
    expect(title.text()).toContain('<img src=x onerror=alert(1)>')

    await wrapper.get('[data-testid="decide-approve"]').trigger('click')
    expect(onDecide).toHaveBeenCalledWith('card_approval', 'approved')
    await wrapper.get('[data-testid="decide-reject"]').trigger('click')
    expect(onDecide).toHaveBeenCalledWith('card_approval', 'rejected')
  })

  it('MessageCard notice/meeting/acceptance titles render Markdown and keep their callbacks', async () => {
    const onDecide = vi.fn()
    const onConfirmMeeting = vi.fn()
    const onDeferMeeting = vi.fn()

    const notice = mount(MessageCard, {
      props: {
        card: { kind: 'notice', id: 'card_notice', text: '知会 **加粗** `v1` [链接](https://example.com)' },
      },
    })
    const noticeTitle = notice.get('[data-testid="notice-card"] .msg-card-title')
    expect(noticeTitle.find('strong').text()).toBe('加粗')
    expect(noticeTitle.find('code').text()).toBe('v1')
    expect(noticeTitle.find('a').attributes('href')).toBe('https://example.com')

    const meeting = mount(MessageCard, {
      props: {
        card: {
          kind: 'meeting_request',
          id: 'card_meeting',
          title: '周会 **重要** `v2`',
          participantIds: [],
          status: 'pending',
        },
        onConfirmMeeting,
        onDeferMeeting,
      },
    })
    const meetingTitle = meeting.get('[data-testid="meeting-request-card"] .msg-card-title')
    expect(meetingTitle.find('strong').text()).toBe('重要')
    expect(meetingTitle.find('code').text()).toBe('v2')
    await meeting.get('[data-testid="meeting-request-confirm"]').trigger('click')
    expect(onConfirmMeeting).toHaveBeenCalledTimes(1)
    await meeting.get('[data-testid="meeting-request-defer"]').trigger('click')
    expect(onDeferMeeting).toHaveBeenCalledTimes(1)

    const acceptance = mount(MessageCard, {
      props: {
        card: {
          kind: 'acceptance',
          id: 'card_acceptance',
          title: '验收 **结果** `ok`',
          status: 'pending',
        },
        onDecide,
      },
    })
    const acceptanceTitle = acceptance.get('[data-testid="acceptance-card"] .msg-card-title')
    expect(acceptanceTitle.find('strong').text()).toBe('结果')
    expect(acceptanceTitle.find('code').text()).toBe('ok')
    await acceptance.get('[data-testid="acceptance-accept"]').trigger('click')
    expect(onDecide).toHaveBeenCalledWith('card_acceptance', 'approved')
    await acceptance.get('[data-testid="acceptance-reject"]').trigger('click')
    expect(onDecide).toHaveBeenCalledWith('card_acceptance', 'rejected')
  })

  it('room AcceptanceCard renders inline Markdown safely and keeps accept/reject actions', async () => {
    const onAccept = vi.fn()
    const onReject = vi.fn()
    const wrapper = mount(AcceptanceCard, {
      props: {
        card: {
          kind: 'acceptance',
          id: 'acc_1',
          title: '验收 **卡片标题** `vitest` <script>alert(1)</script> [坏链](javascript:alert(1))',
          status: 'pending',
        },
        onAccept,
        onReject,
      },
    })
    const title = wrapper.get('.acceptance-title')
    expect(title.find('strong').text()).toBe('卡片标题')
    expect(title.find('code').text()).toBe('vitest')
    expect(title.find('script').exists()).toBe(false)
    expect(title.find('a').exists()).toBe(false)
    expect(title.text()).toContain('<script>alert(1)</script>')

    await wrapper.get('[data-testid="acceptance-accept"]').trigger('click')
    expect(onAccept).toHaveBeenCalledTimes(1)
    await wrapper.get('[data-testid="acceptance-reject"]').trigger('click')
    expect(onReject).toHaveBeenCalledTimes(1)
  })

  it('room ApprovalCard and NoticeCard render inline Markdown safely and preserve the approval action', async () => {
    const message: ChatMessage = {
      id: 'msg_approval',
      seq: 1,
      author: 'leader',
      authorName: 'Leader',
      authorKind: 'leader',
      kind: 'approval_request',
      content: [],
      data: {
        action: '审批 **方案** `v3` <img src=x onerror=alert(1)>',
        summary: '说明',
        risk: '低',
        options: ['允许', '拒绝'],
      },
      card: {
        kind: 'approval',
        id: 'msg_approval',
        title: '审批 **方案** `v3`',
        why: '说明',
        risk: '低',
        status: 'pending',
      },
    }
    const onDecide = vi.fn()
    const approval = mount(ApprovalCard, {
      props: { message, decision: { status: 'pending' }, onDecide },
    })
    const approvalTitle = approval.get('.msg-card-title')
    expect(approvalTitle.find('strong').text()).toBe('方案')
    expect(approvalTitle.find('code').text()).toBe('v3')
    expect(approvalTitle.find('img').exists()).toBe(false)
    await approval.get('[data-testid="decide-approve"]').trigger('click')
    expect(onDecide).toHaveBeenCalledWith(message, 'approved')

    const notice = mount(NoticeCard, {
      props: {
        message: {
          id: 'msg_notice',
          seq: 2,
          author: 'leader',
          kind: 'notice',
          content: ['知会 **提醒** `v4` [文档](https://example.com/doc)'],
          data: {},
        },
      },
    })
    const noticeTitle = notice.get('.msg-card-title')
    expect(noticeTitle.find('strong').text()).toBe('提醒')
    expect(noticeTitle.find('code').text()).toBe('v4')
    expect(noticeTitle.find('a').attributes('href')).toBe('https://example.com/doc')
  })

  it('keeps message/card-title clicks inert while hover reply and card actions work', async () => {
    const onReply = vi.fn()
    const onOpenThread = vi.fn()
    const onDecide = vi.fn()
    const card = {
      kind: 'approval' as const,
      id: 'card_thread',
      title: '**加粗** `code` [锚点](#docs)',
      why: '说明',
      risk: '低',
      status: 'pending' as const,
    }
    const Wrapper = defineComponent({
      setup() {
        return () =>
          h(
            MessageBubble,
            {
              messageId: 'msg_card',
              name: 'Leader',
              text: '卡片消息',
              replies: [{ id: 'reply_1', name: 'Leader', text: '回复' }],
              threadEnabled: true,
              onReply,
              onOpenThread,
            },
            { default: () => h(MessageCard, { card, onDecide }) },
          )
      },
    })
    const wrapper = mount(Wrapper)
    const article = wrapper.get('article.msg')

    // Message body / title clicks no longer open threads; text selection stays safe.
    await wrapper.get('.msg-card-title strong').trigger('click')
    expect(onReply).not.toHaveBeenCalled()
    expect(onOpenThread).not.toHaveBeenCalled()
    expect(article.classes()).not.toContain('thread-open')

    // A link in the title stays link-only and never bubbles into a thread action.
    await wrapper.get('.msg-card-title a').trigger('click')
    expect(onReply).not.toHaveBeenCalled()
    expect(onOpenThread).not.toHaveBeenCalled()

    // Card action buttons continue to work without triggering thread interactions.
    await wrapper.get('[data-testid="decide-approve"]').trigger('click')
    expect(onReply).not.toHaveBeenCalled()
    expect(onOpenThread).not.toHaveBeenCalled()
    expect(onDecide).toHaveBeenCalledWith('card_thread', 'approved')

    // The summary row and hover reply affordance are the thread entry points.
    await wrapper.get('[data-testid="message-reply"]').trigger('click')
    expect(onReply).toHaveBeenCalledTimes(1)
    await wrapper.get('[data-testid="thread-summary"]').trigger('click')
    expect(onOpenThread).toHaveBeenCalledTimes(1)
  })
})
