import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { VueWrapper } from '@vue/test-utils'
import type { ChatMessage } from '../../src/api/types'
import type { Route } from '../../src/types'
import DesktopLeaderPage from '../../src/components/leader/DesktopLeaderPage.vue'
import { resetDraftCacheForTests } from '../../src/lib/drafts'
import { resetOutboxCacheForTests } from '../../src/lib/outbox'
import router, { routePath, viewRouteFromRouter } from '../../src/router'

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
      content: ['已有回复 A'],
    }),
  ]
}

function pageFetch(messages: ChatMessage[] = leaderMessages(), kind: 'office' | 'leader' = 'office') {
  return vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    if (url.includes('/messages')) {
      if (init?.method === 'POST') {
        const body = JSON.parse(String(init.body ?? '{}')) as Record<string, unknown>
        return ok({
          message: {
            id: `sent-${Date.now()}`,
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
      return ok({ messages, latestSeq: 3 })
    }
    if (url.match(/\/rooms\/[^/?]+(\?|$)/)) {
      return ok({
        room: {
          id: 'room-la',
          kind,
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
            kind,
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
          {
            id: 'leader-1',
            name: '小周',
            role: 'leader',
            runtime: 'dsh',
            status: 'idle',
            directRoomId: 'room-la',
          },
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
}

function leaderRoute(thread?: string): Route {
  return {
    name: 'leader',
    leaderId: 'leader-1',
    room: 'direct',
    ...(thread ? { thread } : {}),
  }
}

async function waitFor(check: () => boolean, timeoutMs = 1000): Promise<void> {
  const started = Date.now()
  while (!check()) {
    if (Date.now() - started > timeoutMs) throw new Error('waitFor timed out')
    await new Promise((resolve) => setTimeout(resolve, 10))
    await flushPromises()
  }
}

function mountLeaderPage(route: Route, props: Record<string, unknown> = {}, kind: 'office' | 'leader' = 'office') {
  vi.stubGlobal('fetch', pageFetch(leaderMessages(), kind))
  const onNavigate = vi.fn()
  const wrapper = mount(DesktopLeaderPage, {
    attachTo: document.body,
    props: {
      route,
      onNavigate,
      ...props,
    },
  })
  return { wrapper, onNavigate }
}

async function waitMessages(wrapper: VueWrapper): Promise<void> {
  await waitFor(() => wrapper.findAll('[data-testid="message-item"]').length >= 2)
}

beforeEach(() => {
  resetDraftCacheForTests()
  resetOutboxCacheForTests()
})

describe('thread query routing', () => {
  it('parses ?thread= on room routes and builds room paths with it', async () => {
    await router.replace('/rooms/leader-1?thread=reply-a1')
    expect(router.currentRoute.value.name).toBe('leader')
    expect(viewRouteFromRouter(router.currentRoute.value)).toEqual({
      name: 'leader',
      leaderId: 'leader-1',
      room: 'direct',
      thread: 'reply-a1',
    })

    await router.replace('/rooms/leader-1')
    expect(viewRouteFromRouter(router.currentRoute.value)).toEqual({
      name: 'leader',
      leaderId: 'leader-1',
      room: 'direct',
    })
    expect(
      routePath({ name: 'leader', leaderId: 'leader-1', room: 'direct', thread: 'reply-a1' }),
    ).toBe('/rooms/leader-1?thread=reply-a1')
    expect(routePath({ name: 'leader', leaderId: 'leader-1', room: 'direct' })).toBe(
      '/rooms/leader-1',
    )

    // Only the leader room route consumes the thread query.
    expect(
      viewRouteFromRouter({
        name: 'leaders',
        params: {},
        query: { thread: 'root-a' },
      } as never),
    ).toEqual({ name: 'leaders' })
    expect(
      viewRouteFromRouter({
        name: 'leader-config',
        params: { agent: 'leader-1' },
        query: { thread: 'root-a' },
      } as never),
    ).toEqual({ name: 'leader-config', leaderId: 'leader-1' })
    expect(
      viewRouteFromRouter({
        name: 'projects',
        params: {},
        query: { thread: 'root-a' },
      } as never),
    ).toEqual({ name: 'projects' })
  })
})

describe('thread URL state on DesktopLeaderPage', () => {
  it('ignores ?thread= on Leader rooms, shows replies as inline quotes and offers 引用 instead', async () => {
    const { wrapper, onNavigate } = mountLeaderPage(leaderRoute('root-a'), {}, 'leader')
    await waitFor(() => wrapper.findAll('[data-testid="message-item"]').length >= 3)
    expect(wrapper.find('[data-testid="thread-panel"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="thread-summary"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="message-reply"]').exists()).toBe(false)
    expect(wrapper.get('section.room').classes()).not.toContain('thread-open')
    // The existing thread reply is flattened into the main timeline as a one-line quote.
    const reply = wrapper.get('[data-message-id="reply-a1"]')
    expect(reply.get('[data-testid="message-quote-ref"]').text()).toContain('根 A')
    expect(reply.get('[data-testid="message-quote-text"]').text()).toBe('根 A')
    // Quoting puts a one-line reference chip above the leader-room composer.
    await wrapper.get('[data-message-id="root-b"] [data-testid="message-quote"]').trigger('click')
    await flushPromises()
    const chip = wrapper.get('[data-testid="composer-quote"]')
    expect(chip.text()).toContain('引用')
    expect(chip.text()).toContain('根 B')
    expect(onNavigate).not.toHaveBeenCalled()
    // Sending a quote posts a reply referencing the quoted message.
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    editor.innerHTML = '引用回复'
    Object.defineProperty(editor, 'innerText', { configurable: true, get: () => '引用回复' })
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()
    const post = (globalThis.fetch as ReturnType<typeof vi.fn>).mock.calls.find(
      ([url, init]) => String(url).includes('/messages') && init?.method === 'POST',
    )
    expect(post).toBeTruthy()
    expect(JSON.parse(String(post![1]!.body))).toMatchObject({ threadRootId: 'root-b' })
  })

  it('writes ?thread= when opening a thread and removes it when closing', async () => {
    const { wrapper, onNavigate } = mountLeaderPage(leaderRoute())
    await waitMessages(wrapper)
    expect(wrapper.find('[data-testid="thread-panel"]').exists()).toBe(false)

    await wrapper.get('[data-message-id="root-a"] [data-testid="thread-summary"]').trigger('click')
    await flushPromises()
    expect(onNavigate).toHaveBeenLastCalledWith('/rooms/room-la?thread=root-a')
    const panel = wrapper.get('[data-testid="thread-panel"]')
    expect(panel.get('[data-testid="thread-root-text"]').text()).toContain('根 A')

    await panel.get('[data-testid="thread-panel-close"]').trigger('click')
    await flushPromises()
    expect(onNavigate).toHaveBeenLastCalledWith('/rooms/room-la')
    expect(wrapper.find('[data-testid="thread-panel"]').exists()).toBe(false)

    await wrapper.get('[data-message-id="root-b"] [data-testid="message-reply"]').trigger('click')
    await flushPromises()
    expect(onNavigate).toHaveBeenLastCalledWith('/rooms/room-la?thread=root-b')
    expect(wrapper.get('[data-testid="thread-panel"] [data-testid="thread-root-text"]').text()).toContain(
      '根 B',
    )
  })

  it('opens a thread directly from ?thread= on refresh for a loaded root', async () => {
    const { wrapper, onNavigate } = mountLeaderPage(leaderRoute('root-a'))
    await waitMessages(wrapper)
    await waitFor(() => wrapper.find('[data-testid="thread-panel"]').exists())
    expect(wrapper.get('[data-testid="thread-panel"] [data-testid="thread-root-text"]').text()).toContain(
      '根 A',
    )
    expect(onNavigate).not.toHaveBeenCalled()
    expect(wrapper.get('section.room').classes()).toContain('thread-open')
    expect(wrapper.get('section.room').classes()).not.toContain('thread-fullscreen')
    expect(wrapper.find('[data-testid="thread-back"]').exists()).toBe(false)
    expect(wrapper.get('section.room > .composer').isVisible()).toBe(true)
  })

  it('opens the root thread and scrolls/highlights the target reply for a reply deep link', async () => {
    const original = Element.prototype.scrollIntoView
    const scrollSpy = vi.fn()
    Element.prototype.scrollIntoView = scrollSpy
    try {
      const { wrapper } = mountLeaderPage(leaderRoute('reply-a1'))
      await waitMessages(wrapper)
      await waitFor(
        () =>
          wrapper.find('[data-testid="thread-panel"]').exists() &&
          wrapper
            .find('[data-testid="thread-reply"][data-reply-id="reply-a1"]')
            .classes()
            .includes('is-thread-target'),
      )
      expect(
        wrapper.get('[data-testid="thread-panel"] [data-testid="thread-root-text"]').text(),
      ).toContain('根 A')
      const reply = wrapper.get('[data-testid="thread-reply"][data-reply-id="reply-a1"]')
      expect(reply.classes()).toContain('is-thread-target')
      expect(reply.attributes('data-thread-target')).toBe('true')
      expect(scrollSpy).toHaveBeenCalledWith({ behavior: 'smooth', block: 'center' })
    } finally {
      Element.prototype.scrollIntoView = original
    }
  })

  it('shows an explicit missing hint for an unloaded deep-linked id and closes cleanly', async () => {
    const { wrapper, onNavigate } = mountLeaderPage(leaderRoute('missing-old'))
    await waitMessages(wrapper)
    await waitFor(() => wrapper.find('[data-testid="thread-missing"]').exists())
    const panel = wrapper.get('[data-testid="thread-panel"]')
    expect(panel.get('[data-testid="thread-missing"]').text()).toContain('这条消息还没加载')
    expect(panel.find('[data-testid="chat-composer"]').exists()).toBe(false)

    await panel.get('[data-testid="thread-missing-close"]').trigger('click')
    await flushPromises()
    expect(onNavigate).toHaveBeenLastCalledWith('/rooms/room-la')
    expect(wrapper.find('[data-testid="thread-panel"]').exists()).toBe(false)
  })

  it('follows external route query changes (back/forward) to open and close the panel', async () => {
    const { wrapper } = mountLeaderPage(leaderRoute())
    await waitMessages(wrapper)
    expect(wrapper.find('[data-testid="thread-panel"]').exists()).toBe(false)

    await wrapper.setProps({ route: leaderRoute('root-a') })
    await waitFor(() => wrapper.find('[data-testid="thread-panel"]').exists())
    expect(wrapper.get('[data-testid="thread-panel"] [data-testid="thread-root-text"]').text()).toContain(
      '根 A',
    )

    await wrapper.setProps({ route: leaderRoute() })
    await waitFor(() => !wrapper.find('[data-testid="thread-panel"]').exists())
    expect(wrapper.find('[data-testid="thread-panel"]').exists()).toBe(false)
  })

  it('uses fullscreen mode at <=720px with top-left back closing the thread', async () => {
    const originalWidth = window.innerWidth
    Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 600 })
    try {
      const { wrapper, onNavigate } = mountLeaderPage(leaderRoute('root-a'))
      await waitMessages(wrapper)
      await waitFor(() => wrapper.find('[data-testid="thread-panel"]').exists())
      const room = wrapper.get('section.room')
      expect(room.classes()).toContain('thread-open')
      expect(room.classes()).toContain('thread-fullscreen')
      const panel = wrapper.get('[data-testid="thread-panel"]')
      expect(panel.classes()).toContain('thread-panel--fullscreen')
      expect(panel.attributes('data-fullscreen')).toBe('true')
      expect(wrapper.get('[data-testid="thread-back"]').text()).toContain('返回')
      expect(wrapper.get('.room-body').isVisible()).toBe(false)
      expect(wrapper.get('.room-head').isVisible()).toBe(false)
      expect(wrapper.get('section.room > .composer').isVisible()).toBe(false)

      await wrapper.get('[data-testid="thread-back"]').trigger('click')
      await flushPromises()
      expect(onNavigate).toHaveBeenLastCalledWith('/rooms/room-la')
      expect(wrapper.find('[data-testid="thread-panel"]').exists()).toBe(false)
      expect(wrapper.get('section.room').classes()).not.toContain('thread-fullscreen')
      expect(wrapper.get('.room-body').isVisible()).toBe(true)
    } finally {
      Object.defineProperty(window, 'innerWidth', {
        configurable: true,
        writable: true,
        value: originalWidth,
      })
    }
  })

  it('keeps the 380px side panel on wide screens and exposes forceFull for module 7', async () => {
    const wide = mountLeaderPage(leaderRoute('root-a'))
    await waitMessages(wide.wrapper)
    await waitFor(() => wide.wrapper.find('[data-testid="thread-panel"]').exists())
    expect(wide.wrapper.get('section.room').classes()).toContain('thread-open')
    expect(wide.wrapper.get('section.room').classes()).not.toContain('thread-fullscreen')
    expect(wide.wrapper.find('[data-testid="thread-back"]').exists()).toBe(false)
    expect(wide.wrapper.get('.room-body').isVisible()).toBe(true)

    const forced = mountLeaderPage(leaderRoute('root-a'), { forceFull: true })
    await waitMessages(forced.wrapper)
    await waitFor(() => forced.wrapper.find('[data-testid="thread-panel"]').exists())
    expect(forced.wrapper.get('section.room').classes()).toContain('thread-fullscreen')
    expect(forced.wrapper.get('[data-testid="thread-panel"]').classes()).toContain(
      'thread-panel--fullscreen',
    )
    expect(forced.wrapper.get('[data-testid="thread-back"]').exists()).toBe(true)
    expect(forced.wrapper.get('.room-body').isVisible()).toBe(false)

    await forced.wrapper.get('[data-testid="thread-back"]').trigger('click')
    await flushPromises()
    expect(forced.onNavigate).toHaveBeenLastCalledWith('/rooms/room-la')
    expect(forced.wrapper.find('[data-testid="thread-panel"]').exists()).toBe(false)
  })
})
