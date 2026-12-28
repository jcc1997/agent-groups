import { effectScope, nextTick, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { ChatMessage } from '../../src/api/types'
import type { Route, ThreadReplyView } from '../../src/types'
import DesktopLeaderPage from '../../src/components/leader/DesktopLeaderPage.vue'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import ThreadPanel from '../../src/components/ui/ThreadPanel.vue'
import { useLeaderRoom } from '../../src/composables/useLeaderRoom'
import { readRoomDraft, resetDraftCacheForTests, writeRoomDraft } from '../../src/lib/drafts'
import type { LeaderView } from '../../src/lib/leaderView'
import { messageViews } from '../../src/lib/leaderView'
import { readOutbox, resetOutboxCacheForTests } from '../../src/lib/outbox'
import { buildThreadSummary } from '../../src/lib/threadSummary'

function envelope(payload: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(payload),
  } as unknown as Response
}
function ok(data: unknown): Response {
  return envelope({ ok: true, data })
}
function fail(message: string, status = 500): Response {
  return envelope({ ok: false, error: { code: 'INTERNAL', message } }, status)
}

function chatMessage(overrides: Partial<ChatMessage> & Pick<ChatMessage, 'id'>): ChatMessage {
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

function reply(overrides: Partial<ThreadReplyView> & Pick<ThreadReplyView, 'id' | 'name'>): ThreadReplyView {
  return { from: 'leader', text: '', ...overrides }
}

const EMPTY_DRAFT = { html: '', images: [], reference: null }

beforeEach(() => {
  resetDraftCacheForTests()
  resetOutboxCacheForTests()
})

describe('MessageBubble thread affordances', () => {
  it('shows hover reply only when enabled and removes long-press/body-click opening', async () => {
    const onReply = vi.fn()
    const onOpenThread = vi.fn()
    const onMention = vi.fn()

    const disabled = mount(MessageBubble, {
      props: {
        name: '小周',
        text: '普通消息',
        replies: [reply({ id: 'r1', name: '小周', text: '回复' })],
        onReply,
        onOpenThread,
        onMention,
      },
    })
    expect(disabled.find('[data-testid="message-reply"]').exists()).toBe(false)
    expect(disabled.find('[data-testid="thread-summary"]').exists()).toBe(false)

    vi.useFakeTimers()
    const wrapper = mount(MessageBubble, {
      props: {
        messageId: 'root',
        name: '小周',
        text: '根消息',
        content: ['根消息'],
        threadEnabled: true,
        replies: [reply({ id: 'r1', name: '小周', at: '15:40', text: '第一句' })],
        onReply,
        onOpenThread,
        onMention,
      },
    })

    const replyButton = wrapper.get('[data-testid="message-reply"]')
    expect(replyButton.text()).toContain('回复')
    await replyButton.trigger('click')
    expect(onReply).toHaveBeenCalledTimes(1)

    // Old long-press timers are gone on both the message and the avatar.
    await wrapper.get('article').trigger('pointerdown', { clientX: 10, clientY: 10 })
    await wrapper.get('.msg-avatar-wrap').trigger('pointerdown', { clientX: 10, clientY: 10 })
    vi.advanceTimersByTime(700)
    expect(onReply).toHaveBeenCalledTimes(1)
    expect(onMention).not.toHaveBeenCalled()

    // Clicking the message body itself is inert (safe text selection).
    await wrapper.get('article').trigger('click')
    await wrapper.get('[data-testid="message-text"]').trigger('click')
    expect(onReply).toHaveBeenCalledTimes(1)
    expect(onOpenThread).not.toHaveBeenCalled()

    // Avatar right-click opens the 「@ 他」 menu instead of long-press mention.
    await wrapper.get('.msg-avatar-wrap').trigger('contextmenu')
    expect(wrapper.find('[data-testid="avatar-menu"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="avatar-mention"]').text()).toBe('@ 他')
    await wrapper.get('[data-testid="avatar-mention"]').trigger('click')
    expect(onMention).toHaveBeenCalledWith('小周')
    expect(wrapper.find('[data-testid="avatar-menu"]').exists()).toBe(false)
  })

  it('shows count/who/latest in the summary row, opens on click and updates without auto-opening', async () => {
    const onOpenThread = vi.fn()
    const onReply = vi.fn()
    const wrapper = mount(MessageBubble, {
      props: {
        messageId: 'root',
        name: '小周',
        text: '根消息',
        content: ['根消息'],
        threadEnabled: true,
        onReply,
        onOpenThread,
        replies: [reply({ id: 'r1', name: '小周', at: '15:40', text: '第一句' })],
      },
    })

    const summary = wrapper.get('[data-testid="thread-summary"]')
    expect(summary.text()).toContain('1 条回复')
    expect(summary.text()).toContain('小周')
    expect(summary.text()).toContain('15:40')
    await summary.trigger('click')
    expect(onOpenThread).toHaveBeenCalledTimes(1)
    expect(wrapper.find('.msg-thread').exists()).toBe(false)

    // A new reply updates the row only: no auto-expand / auto-open.
    await wrapper.setProps({
      replies: [
        reply({ id: 'r1', name: '小周', at: '15:40', text: '第一句' }),
        reply({ id: 'r2', name: '阿牛', at: '15:42', text: '第二句' }),
      ],
    })
    await nextTick()
    const updated = wrapper.get('[data-testid="thread-summary"]')
    expect(updated.text()).toContain('2 条回复')
    expect(updated.text()).toContain('阿牛')
    expect(updated.text()).toContain('15:42')
    expect(onOpenThread).toHaveBeenCalledTimes(1)
    expect(onReply).not.toHaveBeenCalled()
    expect(wrapper.find('.msg-thread').exists()).toBe(false)
  })

  it('shows the unresolved request hint and drops it once a decision exists', async () => {
    const root = chatMessage({
      id: 'root',
      seq: 1,
      content: ['根消息'],
    })
    const requestReply = reply({
      id: 'r1',
      name: '阿牛',
      at: '15:41',
      seq: 2,
      content: ['做完了', { type: 'request', kind: 'handback', body: '请确认' }],
    })
    const pending = buildThreadSummary(
      { ...root, replies: [requestReply] },
      { leaderName: '小周' },
    )
    expect(pending.pendingRequest?.text).toBe('Handback 等小周批')

    // A decision in the same thread resolves the request.
    const resolved = buildThreadSummary(
      {
        ...root,
        replies: [
          requestReply,
          reply({
            id: 'r2',
            name: '小周',
            seq: 3,
            content: [{ type: 'decision', request: 'r1', approve: true }],
          }),
        ],
      },
      { leaderName: '小周' },
    )
    expect(resolved.pendingRequest).toBeUndefined()

    // A decision elsewhere in the loaded room also resolves it.
    const resolvedInRoom = buildThreadSummary(root, {
      leaderName: '小周',
      messages: [
        requestReply,
        chatMessage({
          id: 'r2',
          seq: 3,
          threadRootId: 'root',
          content: [{ type: 'decision', request: 'r1', approve: true }],
        }),
      ],
    })
    expect(resolvedInRoom.pendingRequest).toBeUndefined()

    const finalRollup = buildThreadSummary(
      {
        ...root,
        replies: [
          reply({
            id: 'r3',
            name: '小周',
            seq: 4,
            content: [{ type: 'request', kind: 'final_rollup', body: '请验收' }],
          }),
        ],
      },
      { cosName: 'CoS' },
    )
    expect(finalRollup.pendingRequest?.text).toBe('Final Rollup 等 CoS 批')

    const wrapper = mount(MessageBubble, {
      props: {
        messageId: 'root',
        name: '小周',
        text: '根消息',
        content: ['根消息'],
        threadEnabled: true,
        leaderName: '小周',
        replies: [requestReply],
      },
    })
    expect(wrapper.get('[data-testid="thread-summary"]').text()).toContain('Handback 等小周批')

    await wrapper.setProps({
      replies: [
        requestReply,
        reply({
          id: 'r2',
          name: '小周',
          at: '15:42',
          seq: 3,
          content: [{ type: 'decision', request: 'r1', approve: true }],
        }),
      ],
    })
    await nextTick()
    expect(wrapper.get('[data-testid="thread-summary"]').text()).not.toContain('Handback 等小周批')
  })

  it('drops the unresolved request hint when the server request projection is withdrawn', () => {
    const root = chatMessage({
      id: 'root',
      seq: 1,
      content: ['根消息'],
    })
    const withdrawnReply = reply({
      id: 'r1',
      name: '阿牛',
      at: '15:41',
      seq: 2,
      content: ['做完了', { type: 'request', kind: 'handback', body: '请确认' }],
      requests: [{ status: 'withdrawn' }],
    })
    const withdrawn = buildThreadSummary(
      { ...root, replies: [withdrawnReply] },
      { leaderName: '小周' },
    )
    expect(withdrawn.pendingRequest).toBeUndefined()

    const pendingReply = reply({
      ...withdrawnReply,
      requests: [{ status: 'pending' }],
    })
    const pending = buildThreadSummary(
      { ...root, replies: [pendingReply] },
      { leaderName: '小周' },
    )
    expect(pending.pendingRequest?.text).toBe('Handback 等小周批')
  })
})

describe('ThreadPanel rendering and reply actions', () => {
  function mountPanel(overrides: Record<string, unknown> = {}) {
    const onClose = vi.fn()
    const onSend = vi.fn(() => null)
    const onUpdateDraftHtml = vi.fn()
    const onUpdateDraftState = vi.fn()
    const onRetryReply = vi.fn()
    const onDeleteReply = vi.fn()
    const wrapper = mount(ThreadPanel, {
      props: {
        root: {
          id: 'root',
          from: 'leader',
          name: '小周',
          role: 'Leader',
          text: '根消息',
          content: ['根消息'],
          at: '15:38',
        },
        replies: [
          reply({ id: 'r2', name: '小周', at: '15:41', seq: 4, text: '第二条' }),
          reply({ id: 'r1', name: 'CoS', role: 'CoS', at: '15:40', seq: 3, text: '第一条' }),
        ],
        draft: EMPTY_DRAFT,
        draftKey: 'room:room-la:thread:root',
        onClose,
        onSend,
        onUpdateDraftHtml,
        onUpdateDraftState,
        onRetryReply,
        onDeleteReply,
        ...overrides,
      },
    })
    return { wrapper, onClose, onSend, onRetryReply, onDeleteReply }
  }

  it('renders the root and seq-ordered replies without nested reply controls, and closes', async () => {
    const { wrapper, onClose } = mountPanel()
    expect(wrapper.get('[data-testid="thread-panel"]').classes()).toContain('thread-panel')
    // No meaningless "thread" title bar: only the compact close control remains.
    expect(wrapper.find('.thread-panel-title').exists()).toBe(false)
    expect(wrapper.find('.thread-panel-head-start').exists()).toBe(false)
    const close = wrapper.get('[data-testid="thread-panel-close"]')
    expect(close.attributes('aria-label')).toBe('关闭 thread')
    expect(wrapper.get('.thread-panel-head').text().trim()).toBe('')
    expect(wrapper.get('[data-testid="thread-root-text"]').text()).toContain('根消息')
    expect(wrapper.get('[data-testid="thread-root"]').text()).toContain('小周')
    expect(wrapper.get('[data-testid="thread-root"]').text()).toContain('15:38')

    const replies = wrapper.findAll('[data-testid="thread-reply"]')
    expect(replies.map((item) => item.attributes('data-reply-id'))).toEqual(['r1', 'r2'])
    expect(replies.map((item) => item.find('[data-testid="thread-reply-text"]').text())).toEqual(['第一条', '第二条'])
    expect(wrapper.get('[data-testid="thread-replies-divider"]').text()).toContain('2 条回复')

    // No nested threads inside the panel.
    expect(wrapper.find('[data-testid="message-reply"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="thread-summary"]').exists()).toBe(false)
    expect(wrapper.findAll('.thread-reply .msg-thread')).toHaveLength(0)

    await wrapper.get('[data-testid="thread-panel-close"]').trigger('click')
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('shows an empty state and thread-scoped composer placeholder', async () => {
    const { wrapper, onSend } = mountPanel({
      replies: [],
      draft: { html: 'thread draft', images: [], reference: null },
    })
    await flushPromises()
    expect(wrapper.find('[data-testid="thread-empty"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="thread-reply"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="chat-composer"]').attributes('data-placeholder')).toBe('回复…')
    expect(wrapper.get('[data-testid="chat-composer"]').attributes('aria-label')).toBe('回复线程')
    // Thread reply uses the borderless composer (no double border with the panel).
    expect(wrapper.get('.thread-panel-composer .composer').classes()).toContain('composer--borderless')
    // Narrow thread column (111): input stacks above a toolbar with +/send, so
    // long text wraps/scrolls inside the editor and never runs under buttons.
    const toolbar = wrapper.get('.thread-panel-composer .composer-toolbar')
    expect(toolbar.find('[data-testid="composer-attach"]').exists()).toBe(true)
    expect(toolbar.find('[data-testid="chat-send"]').exists()).toBe(true)
    expect(toolbar.find('[data-testid="chat-composer"]').exists()).toBe(false)
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('thread draft')

    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()
    expect(onSend).toHaveBeenCalledTimes(1)
    expect((onSend.mock.calls[0]![0] as { text: string }).text).toBe('thread draft')
  })

  it('renders failed replies with reason and retry/delete actions', async () => {
    const { wrapper, onRetryReply, onDeleteReply } = mountPanel({
      replies: [
        reply({
          id: 'local_failed',
          name: '你',
          text: 'bad reply',
          content: ['bad reply'],
          failed: true,
          errorText: 'thread boom',
          seq: 0,
        }),
      ],
    })
    const failure = wrapper.get('[data-testid="thread-reply-failure"]')
    expect(failure.text()).toContain('thread boom')
    const failedReply = wrapper.get('[data-testid="thread-reply"]')
    await failedReply.get('[data-testid="message-retry"]').trigger('click')
    expect(onRetryReply).toHaveBeenCalledWith('local_failed')
    await failedReply.get('[data-testid="message-delete"]').trigger('click')
    expect(onDeleteReply).toHaveBeenCalledWith('local_failed')
  })
})

describe('messageViews thread reply ordering and failure projection', () => {
  it('orders replies by seq and carries pending/failed/error state', () => {
    const views = messageViews(
      [
        chatMessage({ id: 'root', seq: 1, content: ['root'] }),
        chatMessage({ id: 'later', seq: 8, threadRootId: 'root', content: ['later'] }),
        chatMessage({
          id: 'local_failed',
          seq: 0,
          threadRootId: 'root',
          content: ['failed'],
          failed: true,
          errorText: 'boom',
        }),
        chatMessage({ id: 'earlier', seq: 4, threadRootId: 'root', content: ['earlier'] }),
      ],
      { leaderId: 'leader-1', leaderName: 'Leader' },
    )
    const replies = views.top[0]?.replies ?? []
    expect(replies.map((item) => item.id)).toEqual(['earlier', 'later', 'local_failed'])
    expect(replies[0]).toMatchObject({ seq: 4 })
    expect(replies[2]).toMatchObject({
      failed: true,
      errorText: 'boom',
      threadRootId: 'root',
    })
  })
})

describe('messageViews single derived message model', () => {
  it('spreads every ChatMessage field and derived display field into roots and replies alike', () => {
    const shared = {
      seq: 1,
      author: 'leader-1',
      authorKind: 'leader',
      authorName: '小周',
      kind: 'text',
      content: ['正文'],
      data: { source: 'test' },
      images: [{ id: 'img-1', url: '/api/v1/images/img-1' }],
      mentions: ['leader-1'],
      requests: [{ status: 'pending' }],
      decisions: [{ request: 'req-1', approve: true }],
      bossAuthored: true,
      viewId: 'view-1',
      viewUrl: '/projects/p1',
      ts: '2026-12-28T10:00:00Z',
      pending: true,
      failed: true,
      errorText: 'boom',
      clientRequestId: 'cid-1',
    }
    const views = messageViews(
      [
        chatMessage({ ...shared, id: 'root' }),
        chatMessage({ ...shared, id: 'reply', threadRootId: 'root' }),
      ],
      { leaderId: 'leader-1', leaderName: '小周', cosName: 'CoS' },
    )
    const root = views.top[0]!
    const reply = views.repliesByRoot.get('root')![0]!
    const asRecord = (value: unknown) => value as Record<string, unknown>
    for (const field of [...Object.keys(shared), 'from', 'name', 'text', 'at', 'seed', 'role', 'authorId']) {
      expect(asRecord(reply)[field], field).toEqual(asRecord(root)[field])
    }
    expect(root).toMatchObject({
      from: 'leader',
      name: '小周',
      text: '正文',
      seed: 'leader-1',
      role: undefined,
      authorId: 'leader-1',
      kind: 'text',
      data: { source: 'test' },
      bossAuthored: true,
      viewId: 'view-1',
      viewUrl: '/projects/p1',
      pending: true,
      failed: true,
      errorText: 'boom',
    })
    expect(root.at).toBe(reply.at)
    expect(root.at).not.toBe('')
  })
})

function leaderView(id: string, name: string, directRoomId: string): LeaderView {
  return { id, name, directRoomId, skillIds: [] } as unknown as LeaderView
}
function routeFor(leaderId: string): Route {
  return { name: 'leader', leaderId, room: 'direct' } as unknown as Route
}

function leaderMessages(): ChatMessage[] {
  return [
    chatMessage({ id: 'root-a', seq: 1, content: ['根 A'] }),
    chatMessage({ id: 'root-b', seq: 2, content: ['根 B'] }),
    chatMessage({
      id: 'reply-a1',
      seq: 3,
      threadRootId: 'root-a',
      author: 'boss',
      authorKind: 'boss',
      authorName: '你',
      content: ['已有回复 A', { type: 'request', kind: 'handback', body: '请确认' }],
    }),
  ]
}

function roomFetch(options: {
  messages?: ChatMessage[]
  onPost?: (body: Record<string, unknown>) => Response | undefined
  kind?: 'office' | 'leader'
} = {}) {
  const messages = options.messages ?? leaderMessages()
  const kind = options.kind ?? 'office'
  return vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    if (url.includes('/images') && init?.method === 'POST') return fail('disk full')
    if (url.includes('/messages')) {
      if (init?.method === 'POST') {
        const body = JSON.parse(String(init.body ?? '{}')) as Record<string, unknown>
        const custom = options.onPost?.(body)
        if (custom) return custom
        return ok({
          message: {
            id: `msg-posted-${Date.now()}`,
            seq: 10,
            author: 'boss',
            authorKind: 'boss',
            kind: 'text',
            content: body.content,
            threadRootId: body.threadRootId,
            clientRequestId: body.clientRequestId,
          },
        })
      }
      const latestSeq = messages.reduce((max, message) => Math.max(max, message.seq ?? 0), 0)
      return ok({ messages, latestSeq })
    }
    if (url.match(/\/rooms\/[^/?]+(\?|$)/)) {
      const id = url.match(/\/rooms\/([^/?]+)/)?.[1] ?? 'room-la'
      return ok({ room: { id, kind, status: 'open', latestSeq: 0, members: [] } })
    }
    if (url.includes('/rooms')) return ok({ rooms: [] })
    return ok({})
  })
}

async function setupLeaderRoom(fetchMock: ReturnType<typeof vi.fn>, leaderName = '小周') {
  vi.stubGlobal('fetch', fetchMock)
  const currentLeader = ref(leaderView('leader-1', leaderName, 'room-la'))
  const scope = effectScope()
  const controller = scope.run(() =>
    useLeaderRoom({
      route: () => routeFor('leader-1'),
      leader: () => currentLeader.value,
      navigate: vi.fn(),
    }),
  )!
  await flushPromises()
  return { controller, scope, currentLeader }
}

describe('useLeaderRoom thread drafts, summary, send and failure flow', () => {
  it('isolates thread drafts from the main draft and other threads', async () => {
    const fetchMock = roomFetch()
    writeRoomDraft('room-la', { html: 'main draft', images: [], reference: null })
    const { controller, scope } = await setupLeaderRoom(fetchMock)

    expect(controller.currentMessages.value.map((message) => message.id)).toEqual(['root-a', 'root-b'])
    const rootA = controller.currentMessages.value[0]!
    const rootB = controller.currentMessages.value[1]!

    // The loaded thread reply with an unresolved Handback feeds the summary.
    expect(controller.threadSummaryFor(rootA).pendingRequest?.text).toBe('Handback 等小周批')

    controller.startThread(rootA)
    await nextTick()
    expect(controller.threadRoot.value?.id).toBe('root-a')
    expect(controller.threadDraftKey.value).toBe('room:room-la:thread:root-a')
    expect(controller.threadReplies.value.map((item) => item.id)).toEqual(['reply-a1'])
    expect(controller.threadDraft.value.html).toBe('')

    controller.updateThreadDraftHtml('draft A')
    await nextTick()
    expect(readRoomDraft('room:room-la:thread:root-a').html).toBe('draft A')
    expect(readRoomDraft('room-la').html).toBe('main draft')

    controller.startThread(rootB)
    await nextTick()
    expect(controller.threadDraftKey.value).toBe('room:room-la:thread:root-b')
    expect(controller.threadDraft.value.html).toBe('')
    controller.updateThreadDraft({ html: 'draft B', images: [], reference: null })
    await nextTick()
    expect(readRoomDraft('room:room-la:thread:root-b').html).toBe('draft B')

    controller.startThread(rootA)
    await nextTick()
    expect(controller.threadDraftKey.value).toBe('room:room-la:thread:root-a')
    expect(controller.threadDraft.value.html).toBe('draft A')
    controller.startThread(rootB)
    await nextTick()
    expect(controller.threadDraft.value.html).toBe('draft B')
    expect(readRoomDraft('room-la').html).toBe('main draft')

    scope.stop()
  })

  it('sends thread replies with threadRootId and clears only the thread draft', async () => {
    const posts: Record<string, unknown>[] = []
    const fetchMock = roomFetch({
      onPost: (body) => {
        posts.push(body)
        return ok({
          message: {
            id: 'msg-thread-1',
            seq: 10,
            author: 'boss',
            authorKind: 'boss',
            kind: 'text',
            content: body.content,
            threadRootId: body.threadRootId,
            clientRequestId: body.clientRequestId,
          },
        })
      },
    })
    writeRoomDraft('room-la', { html: 'main draft', images: [], reference: null })
    const { controller, scope } = await setupLeaderRoom(fetchMock)
    const rootA = controller.currentMessages.value[0]!

    controller.startThread(rootA)
    await nextTick()
    controller.updateThreadDraftHtml('thread hello')
    await nextTick()

    const result = await controller.sendThread({
      html: 'thread hello',
      text: 'thread hello',
      images: [],
      tokens: [],
      mentions: [],
    })
    await flushPromises()
    expect(result).toBeNull()
    expect(posts).toHaveLength(1)
    expect(posts[0]).toMatchObject({
      kind: 'text',
      content: ['thread hello'],
      threadRootId: 'root-a',
    })
    expect(posts[0]?.clientRequestId).toBeTruthy()

    expect(controller.threadReplies.value.map((item) => item.id)).toContain('msg-thread-1')
    expect(controller.threadDraft.value.html).toBe('')
    expect(readRoomDraft('room:room-la:thread:root-a')).toEqual({ html: '', images: [], reference: null })
    expect(readRoomDraft('room-la').html).toBe('main draft')
    expect(readOutbox('room-la')).toEqual([])
    scope.stop()
  })

  it('keeps failed thread replies in the thread with retry and delete', async () => {
    const posts: Record<string, unknown>[] = []
    let failBadReply = true
    const fetchMock = roomFetch({
      onPost: (body) => {
        posts.push(body)
        const text = Array.isArray(body.content) ? String(body.content[0] ?? '') : ''
        if (text === 'bad reply' && failBadReply) {
          failBadReply = false
          return fail('thread boom', 500)
        }
        if (text === 'bad reply') {
          return ok({
            message: {
              id: 'msg-retried',
              seq: 11,
              author: 'boss',
              authorKind: 'boss',
              kind: 'text',
              content: body.content,
              threadRootId: body.threadRootId,
              clientRequestId: body.clientRequestId,
            },
          })
        }
        if (text === 'bad delete') return fail('delete boom', 500)
        return undefined
      },
    })
    writeRoomDraft('room-la', { html: 'main draft', images: [], reference: null })
    const { controller, scope } = await setupLeaderRoom(fetchMock)
    const rootA = controller.currentMessages.value[0]!
    controller.startThread(rootA)
    await nextTick()

    controller.updateThreadDraftHtml('bad reply')
    await nextTick()
    expect(
      await controller.sendThread({ html: 'bad reply', text: 'bad reply', images: [], tokens: [], mentions: [] }),
    ).toBeNull()
    await flushPromises()

    let failed = controller.threadReplies.value.find((item) => item.failed && item.text === 'bad reply')
    expect(failed).toBeTruthy()
    expect(failed?.errorText).toBe('thread boom')
    expect(failed?.threadRootId).toBe('root-a')
    expect(readRoomDraft('room:room-la:thread:root-a')).toEqual({ html: '', images: [], reference: null })
    expect(readRoomDraft('room-la').html).toBe('main draft')
    expect(readOutbox('room-la')).toHaveLength(1)

    expect(await controller.retrySend(failed!.id)).toBeNull()
    await flushPromises()
    const retryPost = posts[posts.length - 1]!
    expect(retryPost).toMatchObject({ content: ['bad reply'], threadRootId: 'root-a' })
    expect(controller.threadReplies.value.some((item) => item.id === 'msg-retried')).toBe(true)
    expect(controller.threadReplies.value.some((item) => item.failed)).toBe(false)
    expect(readOutbox('room-la')).toEqual([])

    controller.updateThreadDraftHtml('bad delete')
    await nextTick()
    expect(
      await controller.sendThread({ html: 'bad delete', text: 'bad delete', images: [], tokens: [], mentions: [] }),
    ).toBeNull()
    await flushPromises()
    failed = controller.threadReplies.value.find((item) => item.failed && item.text === 'bad delete')
    expect(failed).toBeTruthy()
    controller.deleteMessage(failed!.id)
    await nextTick()
    expect(controller.threadReplies.value.some((item) => item.id === failed!.id)).toBe(false)
    expect(readOutbox('room-la')).toEqual([])
    scope.stop()
  })

  it('keeps thread content/draft on image upload pre-send failure and creates no reply', async () => {
    const fetchMock = roomFetch()
    writeRoomDraft('room-la', { html: 'main draft', images: [], reference: null })
    const { controller, scope } = await setupLeaderRoom(fetchMock)
    const rootA = controller.currentMessages.value[0]!
    controller.startThread(rootA)
    await nextTick()
    controller.updateThreadDraftHtml('thread upload')
    await nextTick()
    const before = controller.threadReplies.value.length

    const file = new File([new Uint8Array([1, 2, 3])], 'shot.png', { type: 'image/png' })
    const result = await controller.sendThread({
      html: 'thread upload',
      text: 'thread upload',
      images: [file],
      tokens: [],
      mentions: [],
    })
    await flushPromises()
    expect(result).toBeTruthy()
    expect(controller.threadReplies.value).toHaveLength(before)
    expect(readOutbox('room-la')).toEqual([])
    expect(controller.threadDraft.value.html).toBe('thread upload')
    expect(readRoomDraft('room:room-la:thread:root-a').html).toBe('thread upload')
    expect(readRoomDraft('room-la').html).toBe('main draft')
    scope.stop()
  })
})

describe('Leader rooms: no thread, replies become one-line references', () => {
  it('flattens replies as quotes, ignores thread actions and sends a quoted reference', async () => {
    const posts: Record<string, unknown>[] = []
    const fetchMock = roomFetch({
      kind: 'leader',
      onPost: (body) => {
        posts.push(body)
        return ok({
          message: {
            id: 'msg-quote-1',
            seq: 10,
            author: 'boss',
            authorKind: 'boss',
            kind: 'text',
            content: body.content,
            threadRootId: body.threadRootId,
            clientRequestId: body.clientRequestId,
          },
        })
      },
    })
    const { controller, scope } = await setupLeaderRoom(fetchMock)

    expect(controller.isTeamRoom.value).toBe(false)
    // Replies are flattened into the main timeline with a one-line quote of the root.
    const reply = controller.currentMessages.value.find((message) => message.id === 'reply-a1')
    expect(reply).toBeTruthy()
    expect(reply?.quote).toMatchObject({ id: 'root-a', text: '根 A' })
    expect(reply?.replies).toBeUndefined()

    // Thread entry is inert in Leader rooms.
    const rootA = controller.currentMessages.value.find((message) => message.id === 'root-a')!
    controller.startThread(rootA)
    await nextTick()
    expect(controller.threadOpen.value).toBe(false)
    await expect(
      controller.sendThread({ html: 'x', text: 'x', images: [], tokens: [], mentions: [] }),
    ).resolves.toContain('引用')

    // Quote a message → composer quote target → send carries threadRootId.
    controller.quoteMessage(rootA)
    expect(controller.leaderQuoteTarget.value).toMatchObject({ id: 'root-a', name: '小周', text: '根 A' })
    const result = await controller.send({
      html: '引用一下',
      text: '引用一下',
      images: [],
      tokens: [],
      mentions: [],
    })
    await flushPromises()
    expect(result).toBeNull()
    expect(posts[0]).toMatchObject({ content: ['引用一下'], threadRootId: 'root-a' })
    expect(controller.leaderQuoteTarget.value).toBeNull()

    // Quoting an existing reply targets its root, not a nested thread.
    controller.quoteMessage(reply!)
    expect(controller.leaderQuoteTarget.value?.id).toBe('root-a')
    controller.cancelQuote()
    expect(controller.leaderQuoteTarget.value).toBeNull()
    scope.stop()
  })
})

describe('DesktopLeaderPage thread panel wiring', () => {
  it('opens a thread with 380px panel, sends through threadRootId, isolates drafts and keeps main conversation usable', async () => {
    const pageMessages = leaderMessages()
    const posts: Record<string, unknown>[] = []
    const fetchMock = vi.fn(async (input: string, init?: RequestInit) => {
      const url = String(input)
      if (url.includes('/images') && init?.method === 'POST') return fail('disk full')
      if (url.includes('/messages')) {
        if (init?.method === 'POST') {
          const body = JSON.parse(String(init.body ?? '{}')) as Record<string, unknown>
          posts.push(body)
          return ok({
            message: {
              id: 'msg-page-thread',
              seq: 4,
              author: 'boss',
              authorKind: 'boss',
              kind: 'text',
              content: body.content,
              threadRootId: body.threadRootId,
              clientRequestId: body.clientRequestId,
            },
          })
        }
        return ok({ messages: pageMessages, latestSeq: 3 })
      }
      if (url.match(/\/rooms\/[^/?]+(\?|$)/)) {
        return ok({
          room: {
            id: 'room-la',
            kind: 'office',
            status: 'open',
            latestSeq: 3,
            members: ['boss', 'cos', 'leader-1'],
          },
        })
      }
      if (url.includes('/rooms')) {
        return ok({
          rooms: [
            {
              id: 'room-la',
              kind: 'office',
              agentId: 'leader-1',
              status: 'open',
              latestSeq: 3,
              members: ['boss', 'cos', 'leader-1'],
            },
          ],
        })
      }
      if (url.includes('/agents')) {
        return ok({
          agents: [
            { id: 'leader-1', name: '小周', role: 'leader', runtime: 'dsh', status: 'idle', directRoomId: 'room-la' },
          ],
        })
      }
      if (url.includes('/sites')) return ok({ sites: [] })
      if (url.includes('/skills')) return ok({ skills: [] })
      if (url.includes('/nodes')) return ok({ nodes: [] })
      if (url.includes('/cos')) {
        return ok({
          agent: { id: 'cos', name: 'CoS', role: 'cos', runtime: 'dsh', status: 'idle' },
          roomId: 'room-cos',
          currentRoomId: 'room-cos',
        })
      }
      if (url.includes('/meta')) return ok({ runtimes: [] })
      return ok({})
    })
    vi.stubGlobal('fetch', fetchMock)

    const wrapper = mount(DesktopLeaderPage, {
      attachTo: document.body,
      props: {
        route: { name: 'leader', leaderId: 'leader-1', room: 'direct' } as Route,
        mobile: false,
        onNavigate: vi.fn(),
      },
    })
    async function waitFor(check: () => boolean, timeoutMs = 1000): Promise<void> {
      const started = Date.now()
      while (!check()) {
        if (Date.now() - started > timeoutMs) throw new Error('waitFor timed out')
        await new Promise((resolve) => setTimeout(resolve, 10))
        await flushPromises()
      }
    }
    await waitFor(() => wrapper.findAll('[data-testid="message-item"]').length >= 2)
    expect(wrapper.find('[data-testid="thread-panel"]').exists()).toBe(false)
    const rootASummary = wrapper.get('[data-message-id="root-a"] [data-testid="thread-summary"]')
    expect(rootASummary.text()).toContain('1 条回复')
    expect(rootASummary.text()).toContain('Handback 等小周批')

    // Hover reply button on root B opens the side panel with root + empty state.
    await wrapper.get('[data-message-id="root-b"] [data-testid="message-reply"]').trigger('click')
    await flushPromises()
    const panel = wrapper.get('[data-testid="thread-panel"]')
    expect(panel.get('[data-testid="thread-root-text"]').text()).toContain('根 B')
    expect(panel.find('[data-testid="thread-empty"]').exists()).toBe(true)
    expect(wrapper.get('section.room').classes()).toContain('thread-open')
    expect(wrapper.findAll('[data-testid="chat-composer"]')).toHaveLength(2)

    // Draft belongs to the thread only.
    const threadEditor = panel.get('[data-testid="chat-composer"]').element as HTMLElement
    threadEditor.innerHTML = 'thread from page'
    Object.defineProperty(threadEditor, 'innerText', { configurable: true, get: () => 'thread from page' })
    await panel.get('[data-testid="chat-composer"]').trigger('input')
    await flushPromises()
    expect(readRoomDraft('room:room-la:thread:root-b').html).toBe('thread from page')
    expect(readRoomDraft('room-la').html).toBe('')

    await panel.get('[data-testid="chat-send"]').trigger('click')
    await waitFor(() => posts.length === 1)
    expect(posts[0]).toMatchObject({ content: ['thread from page'], threadRootId: 'root-b' })
    await waitFor(() => wrapper.find('[data-testid="thread-panel"] [data-testid="thread-reply"]').exists())
    const sentReply = wrapper.get('[data-testid="thread-panel"] [data-testid="thread-reply-text"]')
    expect(sentReply.text()).toContain('thread from page')
    // The new reply updates the main summary row without closing the panel.
    await waitFor(() => wrapper.find('[data-message-id="root-b"] [data-testid="thread-summary"]').exists())
    expect(wrapper.get('[data-message-id="root-b"] [data-testid="thread-summary"]').text()).toContain('1 条回复')
    await waitFor(() => readRoomDraft('room:room-la:thread:root-b').html === '')
    await flushPromises()
    expect(readRoomDraft('room:room-la:thread:root-b')).toEqual({ html: '', images: [], reference: null })

    // Close, then open another thread from its summary row.
    await wrapper.get('[data-testid="thread-panel-close"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="thread-panel"]').exists()).toBe(false)
    await wrapper.get('[data-message-id="root-a"] [data-testid="thread-summary"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="thread-panel"]').get('[data-testid="thread-root-text"]').text()).toContain('根 A')
    expect(wrapper.get('[data-testid="thread-panel"]').findAll('[data-testid="thread-reply"]')).toHaveLength(1)
    wrapper.unmount()
  })
})
