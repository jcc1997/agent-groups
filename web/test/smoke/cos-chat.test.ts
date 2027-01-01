import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Agent, IssueDetail, Project } from '../../src/api/types'
import type { ExecutionNode } from '../../src/api/nodes'
import CoSChat from '../../src/components/CoSChat.vue'
import MessageImages from '../../src/components/ui/MessageImages.vue'
import { createTokenElement } from '../../src/lib/composerTokens'
import { resetDraftCacheForTests, readRoomDraft } from '../../src/lib/drafts'
import { clearPageSettled, reportPageSettled } from '../../src/lib/pageSettled'
import { COS_CHAT_PROJECT_STORAGE_KEY } from '../../src/lib/projectPreference'
import appRouter from '../../src/router'
import { useAgentsStore } from '../../src/stores/agents'
import { useChatQuoteStore } from '../../src/stores/chatQuotes'
import { useCoSStore } from '../../src/stores/cos'
import { COS_CHAT_CLOSED_KEY, useCosChatStore } from '../../src/stores/cosChat'
import { useNodesStore } from '../../src/stores/nodes'
import { usePageRouterStore } from '../../src/stores/pageRouter'
import { useProjectsStore } from '../../src/stores/projects'
import { useRoomsStore } from '../../src/stores/rooms'
import { useViewContextStore } from '../../src/stores/viewContext'

function ok(data: unknown): Response {
  return {
    ok: true,
    status: 200,
    text: async () => JSON.stringify({ ok: true, data }),
  } as unknown as Response
}

function testNode(overrides: Partial<ExecutionNode> = {}): ExecutionNode {
  return {
    id: 'node-a',
    name: 'Node A',
    status: 'online',
    version: '1.2.0',
    platform: 'linux',
    arch: 'amd64',
    compatible: true,
    compatRange: '',
    updateAvailable: false,
    latestVersion: '',
    lastSeenAt: new Date().toISOString(),
    runtimes: [
      {
        id: 'opencode',
        version: '1.0.0',
        models: ['model-a', 'model-b'],
        modelsSource: 'probe',
        modelsStatus: 'ok',
      },
    ],
    ...overrides,
  }
}

function testAgent(overrides: Partial<Agent> = {}): Agent {
  return {
    id: 'cos-1',
    name: 'CoS',
    role: 'cos',
    runtime: 'opencode',
    model: 'model-a',
    status: 'idle',
    statusRaw: 'idle',
    nodeId: 'node-a',
    ...overrides,
  }
}

function testProject(overrides: Partial<Project> & Pick<Project, 'id' | 'name'>): Project {
  return { status: 'active', ...overrides }
}

interface HubMessage {
  id?: string
  seq?: number
  author?: string
  authorKind?: string
  kind?: string
  content?: unknown[]
  data?: Record<string, unknown>
  ts?: string
  viewId?: string
  viewUrl?: string
  [key: string]: unknown
}

function createChatHub(
  options: {
    messages?: HubMessage[]
    agent?: Partial<Agent>
    agents?: Agent[]
    projects?: Project[]
    holdMessages?: boolean
  } = {},
) {
  const initial = options.messages ?? []
  const state = {
    agent: testAgent(options.agent),
    messages: [...initial] as HubMessage[],
    nextSeq: Math.max(0, ...initial.map((message) => Number(message.seq) || 0)),
    posts: [] as Record<string, unknown>[],
    patchBodies: [] as Record<string, unknown>[],
    restartCalls: 0,
    messageGetCount: 0,
  }
  let releaseMessages: (() => void) | null = null
  const messagesGate = options.holdMessages
    ? new Promise<void>((resolve) => {
        releaseMessages = resolve
      })
    : null
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), 'http://localhost')
    const method = (init?.method ?? 'GET').toUpperCase()
    const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined
    if (url.pathname === '/api/v1/cos' && method === 'GET') {
      return ok({
        agent: state.agent,
        config: { runtime: state.agent.runtime, model: state.agent.model },
        effectiveConfig: { runtime: state.agent.runtime, model: state.agent.model },
        prompt: '',
        skills: [],
        roomId: 'room-boss',
        currentRoomId: 'room-boss',
        unreadCount: 0,
      })
    }
    if (url.pathname === '/api/v1/agents' && method === 'GET') return ok({ agents: options.agents ?? [] })
    if (url.pathname === '/api/v1/projects' && method === 'GET') {
      return ok({ projects: options.projects ?? [] })
    }
    if (url.pathname === '/api/v1/rooms' && method === 'GET') return ok({ rooms: [] })
    if (url.pathname === '/api/v1/rooms/room-boss' && method === 'GET') {
      return ok({ id: 'room-boss', kind: 'boss', status: 'open', latestSeq: state.nextSeq, members: [] })
    }
    if (url.pathname === '/api/v1/rooms/room-boss/messages' && method === 'GET') {
      state.messageGetCount += 1
      if (messagesGate) await messagesGate
      const after = Number(url.searchParams.get('afterSeq') ?? '0')
      const messages = after
        ? state.messages.filter((message) => Number(message.seq) > after)
        : state.messages
      return ok({ messages, latestSeq: state.nextSeq, unreadFromSeq: 0 })
    }
    if (url.pathname === '/api/v1/rooms/room-boss/messages' && method === 'POST') {
      state.posts.push(body ?? {})
      state.nextSeq += 1
      const message: HubMessage = {
        id: `srv-${state.nextSeq}`,
        seq: state.nextSeq,
        author: 'boss',
        authorKind: 'boss',
        kind: 'text',
        content: body?.content ?? [],
        data: body?.data,
        ts: '2026-12-26T01:00:00Z',
        clientRequestId: body?.clientRequestId,
        ...(body?.viewId ? { viewId: String(body.viewId) } : {}),
        ...(body?.viewUrl ? { viewUrl: String(body.viewUrl) } : {}),
      }
      state.messages = [...state.messages, message]
      return ok({ message })
    }
    if (url.pathname === '/api/v1/agents/cos-1/config' && method === 'PATCH') {
      state.patchBodies.push(body ?? {})
      state.agent = { ...state.agent, model: typeof body?.model === 'string' ? body.model : state.agent.model }
      return ok({
        agent: state.agent,
        config: { runtime: state.agent.runtime, model: state.agent.model },
        effectiveConfig: { runtime: state.agent.runtime, model: state.agent.model },
      })
    }
    if (url.pathname === '/api/v1/agents/cos-1/restart' && method === 'POST') {
      state.restartCalls += 1
      state.agent = {
        ...state.agent,
        status: 'idle',
        statusRaw: 'idle',
        lastError: undefined,
        lastErrorKind: undefined,
      }
      return ok({ agent: state.agent })
    }
    if (url.pathname === '/api/v1/agents/cos-1/start' && method === 'POST') return ok({ agent: state.agent })
    return ok({})
  })
  vi.stubGlobal('fetch', fetchMock)
  return {
    state,
    fetchMock,
    releaseMessages: () => {
      releaseMessages?.()
    },
  }
}

const Empty = { template: '<div />' }

function chatRouter(): Router {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/rooms', name: 'leaders', component: Empty },
      { path: '/rooms/:room', name: 'leader', component: Empty },
      { path: '/projects', name: 'projects', component: Empty },
      { path: '/projects/:id/playbook', name: 'project-playbook', component: Empty },
      { path: '/projects/:id/docs/:path*', name: 'project-knowledge', component: Empty },
      { path: '/projects/:id/issues/:issueId', name: 'project-issue', component: Empty },
      { path: '/settings/:section?', name: 'settings', component: Empty },
      { path: '/:pathMatch(.*)*', name: 'not-found', component: Empty },
    ],
  })
}

async function mountChat(options: {
  path?: string
  messages?: HubMessage[]
  agent?: Partial<Agent>
  agents?: Agent[]
  projects?: Project[]
  nodes?: ExecutionNode[]
  props?: Record<string, unknown>
  withRouter?: boolean
  seedIssue?: boolean
  attachTo?: HTMLElement
  holdMessages?: boolean
} = {}) {
  const hub = createChatHub({
    messages: options.messages,
    agent: options.agent,
    agents: options.agents,
    projects: options.projects,
    holdMessages: options.holdMessages,
  })
  const nodes = useNodesStore()
  nodes.nodes = options.nodes ?? [testNode()]
  nodes.loaded = true
  nodes.error = ''
  if (options.seedIssue) {
    const projects = useProjectsStore()
    projects.issueDetails['issue-11'] = {
      issue: {
        id: 'issue-11',
        projectId: 'p1',
        title: '断网记账',
        goal: '',
        status: 'open',
        acceptanceRound: 0,
      },
      tasks: [],
    } as unknown as IssueDetail
  }
  const router = options.withRouter === false ? null : chatRouter()
  if (router) {
    await router.push(options.path ?? '/rooms')
    await router.isReady()
  }
  const wrapper = mount(CoSChat, {
    props: options.props ?? {},
    attachTo: options.attachTo,
    global: router ? { plugins: [router] } : undefined,
  })
  await flushPromises()
  await nextTick()
  return { wrapper, router, hub }
}

function setEditor(wrapper: VueWrapper, html: string, text: string): void {
  const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
  editor.innerHTML = html
  Object.defineProperty(editor, 'innerText', { configurable: true, get: () => text })
}

async function typeAndSend(wrapper: VueWrapper, html: string, text: string): Promise<void> {
  setEditor(wrapper, html, text)
  await wrapper.get('[data-testid="chat-composer"]').trigger('input')
  await nextTick()
  await wrapper.get('[data-testid="chat-send"]').trigger('click')
  await flushPromises()
}

beforeEach(() => {
  resetDraftCacheForTests()
})

describe('CoSChat floating window structure and routing', () => {
  it('is a persistent input bar on entry and only the header 「-」 closes it (003)', async () => {
    const { wrapper } = await mountChat()
    const chat = useCosChatStore()
    const root = () => wrapper.get('[data-testid="cos-chat"]')
    // Feedback #003: the CoS window is always there — page entry paints the
    // collapsed input bar and never auto-opens the full dialog (174).
    expect(chat.state).toBe('collapsed')
    expect(chat.open).toBe(false)
    expect(chat.visible).toBe(true)
    expect('autoOpenOnFirstEntry' in chat).toBe(false)
    expect(root().attributes('data-cos-chat-state')).toBe('collapsed')
    expect(root().classes()).toContain('is-collapsed')
    expect(root().classes()).not.toContain('is-open')
    expect((root().element as HTMLElement).style.display).not.toBe('none')
    expect(wrapper.find('[data-testid="chat-composer"]').exists()).toBe(true)
    expect(sessionStorage.getItem('ag.cosChat.firstEntry.v1')).toBeNull()
    wrapper.unmount()

    // Refresh / remount keeps the persistent input bar; the full dialog stays closed.
    const second = await mountChat({ withRouter: false })
    const chatAfterRefresh = useCosChatStore()
    expect(chatAfterRefresh.state).toBe('collapsed')
    expect(chatAfterRefresh.visible).toBe(true)
    const refreshed = second.wrapper.get('[data-testid="cos-chat"]')
    expect(refreshed.attributes('data-cos-chat-state')).toBe('collapsed')
    expect(second.wrapper.find('[data-testid="cos-chat-close"]').exists()).toBe(false)
    expect(second.wrapper.find('[data-testid="cos-chat-context-chip"]').exists()).toBe(false)
    expect(
      second.wrapper.find('[data-testid="cos-chat-project-header"] [data-testid="cos-chat-minimize"]').exists(),
    ).toBe(true)

    chatAfterRefresh.expand()
    await nextTick()
    expect(chatAfterRefresh.state).toBe('open')
    expect(refreshed.attributes('data-cos-chat-state')).toBe('open')
  })

  it('never auto-opens the dialog on entry even after the boss room data is ready and opens prepared on explicit expand (133/174)', async () => {
    const { wrapper, hub } = await mountChat({
      holdMessages: true,
      messages: [
        {
          id: 'm1',
          seq: 1,
          author: 'cos',
          authorKind: 'cos',
          kind: 'text',
          content: ['准备好了再展开'],
          ts: '2026-12-26T01:00:00Z',
        },
      ],
    })
    const chat = useCosChatStore()
    // No auto-open on first entry: data finishing does not pop the dialog open.
    expect(chat.state).toBe('collapsed')
    expect(chat.open).toBe(false)
    expect(wrapper.text()).not.toContain('准备好了再展开')

    hub.releaseMessages()
    await flushPromises()
    await nextTick()
    expect(chat.state).toBe('collapsed')
    expect(chat.open).toBe(false)
    expect(chat.visible).toBe(true)
    expect(wrapper.get('[data-testid="cos-chat"]').attributes('data-cos-chat-state')).toBe('collapsed')

    // An explicit expand still opens with the prepared messages on the first frame.
    chat.expand()
    await nextTick()
    expect(chat.state).toBe('open')
    expect(chat.open).toBe(true)
    expect(wrapper.get('[data-testid="cos-chat"]').attributes('data-cos-chat-state')).toBe('open')
    expect(wrapper.findAll('[data-testid="message-item"]').length).toBeGreaterThan(0)
    expect(wrapper.text()).toContain('准备好了再展开')
  })

  it('defers an explicit expand until the data is ready, then opens and focuses once (133)', async () => {
    const { wrapper, hub } = await mountChat({
      holdMessages: true,
      messages: [
        {
          id: 'm1',
          seq: 1,
          author: 'cos',
          authorKind: 'cos',
          kind: 'text',
          content: ['延迟展开的消息'],
          ts: '2026-12-26T01:00:00Z',
        },
      ],
    })
    const chat = useCosChatStore()
    expect(chat.state).toBe('collapsed')

    // Toggle / ⌘K before the data arrives never switches to a blank open frame.
    chat.toggle()
    await nextTick()
    expect(chat.state).toBe('collapsed')
    expect(wrapper.get('[data-testid="cos-chat"]').attributes('data-cos-chat-pending')).toBe('true')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', metaKey: true, cancelable: true }))
    await nextTick()
    expect(chat.state).toBe('collapsed')
    expect(chat.focusNonce).toBe(0)

    hub.releaseMessages()
    await flushPromises()
    await nextTick()
    await nextTick()
    expect(chat.state).toBe('open')
    expect(chat.focusNonce).toBe(1)
    expect(wrapper.text()).toContain('延迟展开的消息')
    expect(wrapper.findAll('[data-testid="message-item"]').length).toBeGreaterThan(0)
  })

  it('toggles open and the persistent input bar with ⌘J, never steals keys from typing targets, and keeps draft/scroll', async () => {
    const { wrapper, hub } = await mountChat()
    const chat = useCosChatStore()
    const root = () => wrapper.get('[data-testid="cos-chat"]')
    expect(chat.open).toBe(false)
    chat.setOpen(true)
    await nextTick()
    expect(chat.open).toBe(true)

    // Typing targets are never hijacked by ⌘J.
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    editor.dispatchEvent(new KeyboardEvent('keydown', { key: 'j', metaKey: true, bubbles: true }))
    await nextTick()
    expect(chat.open).toBe(true)

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'j', metaKey: true }))
    await nextTick()
    expect(chat.open).toBe(false)
    // Feedback #003: ⌘J falls back to the persistent input bar, never full close.
    expect(chat.state).toBe('collapsed')
    expect(root().attributes('data-cos-chat-state')).toBe('collapsed')
    expect((root().element as HTMLElement).style.display).not.toBe('none')

    // Draft stays while collapsed.
    chat.setOpen(true)
    await nextTick()
    setEditor(wrapper, '<p>还没发的草稿</p>', '还没发的草稿')
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await nextTick()
    expect(readRoomDraft('room-boss').html).toBe('<p>还没发的草稿</p>')

    chat.close()
    await nextTick()
    expect(chat.open).toBe(false)
    chat.setOpen(true)
    await flushPromises()
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('<p>还没发的草稿</p>')
    expect((root().element as HTMLElement).style.display).toBe('')
    expect(useRoomsStore().messagesOf('room-boss').length).toBeGreaterThanOrEqual(0)
    // One boss-room open should fetch messages once (mount + cos-id watcher coalesced).
    expect(hub.state.messageGetCount).toBeLessThanOrEqual(1)
  })

  it('collapses to the input-only bar on outside click with or without a draft (003)', async () => {
    const { wrapper } = await mountChat()
    const chat = useCosChatStore()
    const root = () => wrapper.get('[data-testid="cos-chat"]')
    chat.setOpen(true)
    await nextTick()
    expect(chat.open).toBe(true)
    // The old in-header collapse (074) and collapsed close button (137) are gone;
    // the header 「-」 is the only full close (feedback #003).
    expect(wrapper.find('[data-testid="cos-chat-collapse"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="cos-chat-close"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="cos-chat-minimize"]').exists()).toBe(true)
    expect(wrapper.find('.cos-chat-head, .cos-chat-title').exists()).toBe(false)

    // Clicking inside the window does not collapse it.
    await wrapper.get('.cos-chat-composer').trigger('pointerdown')
    await nextTick()
    expect(chat.open).toBe(true)

    // Empty composer: clicking outside still falls back to the input-only bar
    // (feedback #003) — the window is never fully closed by an outside click.
    document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    await nextTick()
    expect(chat.state).toBe('collapsed')
    expect(chat.collapsed).toBe(true)
    expect(chat.visible).toBe(true)
    expect(root().classes()).toContain('is-collapsed')
    expect(root().attributes('data-cos-chat-state')).toBe('collapsed')
    expect(wrapper.get('.cos-chat-body').attributes('aria-hidden')).toBe('true')
    expect(wrapper.find('[data-testid="chat-composer"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="cos-chat-close"]').exists()).toBe(false)
    expect(root().attributes('data-cos-chat-pending')).toBeUndefined()

    // With a draft: the outside click keeps the compact bottom input bar.
    chat.setOpen(true)
    await nextTick()
    setEditor(wrapper, '<p>还没发的草稿</p>', '还没发的草稿')
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await nextTick()
    document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    await nextTick()
    expect(chat.state).toBe('collapsed')
    expect(chat.collapsed).toBe(true)
    expect(chat.visible).toBe(true)
    expect(root().classes()).toContain('is-collapsed')
    expect(root().attributes('data-cos-chat-state')).toBe('collapsed')
    expect(wrapper.get('.cos-chat-body').attributes('aria-hidden')).toBe('true')
    expect(wrapper.find('[data-testid="chat-composer"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="cos-chat-close"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="cos-chat-context-chip"]').exists()).toBe(false)

    // Focus or click on the compact input bar expands back to the full dialog.
    await wrapper.get('[data-testid="chat-composer"]').trigger('focusin')
    await nextTick()
    expect(chat.open).toBe(true)
    expect(chat.focusNonce).toBeGreaterThan(0)

    document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    await nextTick()
    expect(chat.collapsed).toBe(true)
    await wrapper.get('.cos-chat-composer').trigger('pointerdown')
    await nextTick()
    expect(chat.open).toBe(true)

    // Clearing the draft no longer hides the window: the bar stays (常驻).
    setEditor(wrapper, '', '')
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await nextTick()
    document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    await nextTick()
    expect(chat.state).toBe('collapsed')
    expect(chat.visible).toBe(true)
    expect(wrapper.find('[data-testid="cos-chat-close"]').exists()).toBe(false)
  })

  it('fully closes only from the header 「-」, persists the closed state, and reopens from the topbar toggle (003)', async () => {
    const { wrapper } = await mountChat()
    const chat = useCosChatStore()
    const root = () => wrapper.get('[data-testid="cos-chat"]')
    expect(chat.state).toBe('collapsed')
    chat.setOpen(true)
    await nextTick()

    // 「-」 sits in the project header (its far-right control) with a label/title.
    const minimize = wrapper.get('[data-testid="cos-chat-project-header"] [data-testid="cos-chat-minimize"]')
    expect(minimize.text()).toBe('-')
    expect(minimize.attributes('aria-label')).toBeTruthy()
    expect(minimize.attributes('title')).toBeTruthy()
    expect(wrapper.get('[data-testid="cos-chat-project-header"]').element.lastElementChild).toBe(minimize.element)

    await minimize.trigger('click')
    await nextTick()
    expect(chat.state).toBe('hidden')
    expect(chat.visible).toBe(false)
    expect(root().attributes('data-cos-chat-state')).toBe('hidden')
    expect((root().element as HTMLElement).style.display).toBe('none')
    expect(localStorage.getItem(COS_CHAT_CLOSED_KEY)).toBe('1')

    // The closed state survives a remount (new store reads localStorage).
    wrapper.unmount()
    const second = await mountChat({ withRouter: false })
    const chatAfterReload = useCosChatStore()
    expect(chatAfterReload.state).toBe('hidden')
    expect(chatAfterReload.visible).toBe(false)
    expect(second.wrapper.get('[data-testid="cos-chat"]').attributes('data-cos-chat-state')).toBe('hidden')

    // An explicit open (topbar toggle / ⌘K) clears the persisted close.
    chatAfterReload.toggle()
    await nextTick()
    expect(chatAfterReload.state).toBe('open')
    expect(localStorage.getItem(COS_CHAT_CLOSED_KEY)).toBeNull()

    // Topbar/⌘J never fully close: they fall back to the persistent input bar.
    chatAfterReload.toggle()
    await nextTick()
    expect(chatAfterReload.state).toBe('collapsed')
    expect(localStorage.getItem(COS_CHAT_CLOSED_KEY)).toBeNull()
  })

  it('keeps the collapsed bar for image drafts (137)', async () => {
    const { wrapper } = await mountChat()
    const chat = useCosChatStore()
    chat.setOpen(true)
    await nextTick()
    await wrapper.get('[data-testid="chat-composer"]').trigger('paste', {
      clipboardData: {
        files: [new File([new Uint8Array(4)], 'shot.png', { type: 'image/png' })],
        getData: () => '',
      },
    })
    await nextTick()
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)
    document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    await nextTick()
    expect(chat.state).toBe('collapsed')
  })

  it('keeps the collapsed bar for a quoted-reference draft (137)', async () => {
    const { wrapper } = await mountChat()
    const chat = useCosChatStore()
    chat.setOpen(true)
    await nextTick()
    const quotes = useChatQuoteStore()
    quotes.queueQuote({
      projectId: 'p1',
      path: 'prd.board.jsonl',
      nodeId: 'n1',
      text: '引用原文',
      url: '/projects/p1/docs/prd.board.jsonl#n1',
    })
    await nextTick()
    await flushPromises()
    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(true)
    document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    await nextTick()
    expect(chat.state).toBe('collapsed')
  })

  it('ignores pointerdowns inside the teleported image viewer when closing it (120)', async () => {
    const { wrapper } = await mountChat({ attachTo: document.body })
    const chat = useCosChatStore()
    const root = () => wrapper.get('[data-testid="cos-chat"]')
    chat.setOpen(true)
    await nextTick()
    expect(chat.state).toBe('open')

    const images = mount(MessageImages, {
      props: {
        images: [{ url: 'data:image/png;base64,ONE' }, { url: 'data:image/png;base64,TWO' }],
      },
      attachTo: document.body,
    })
    await images.get('[data-testid="msg-image"]').trigger('click')
    await nextTick()

    const viewer = () => document.body.querySelector<HTMLElement>('[data-testid="msg-image-viewer"]')
    expect(viewer()).toBeTruthy()
    // Teleported to <body>: the viewer lives outside the CoS chat root.
    expect(root().element.contains(viewer())).toBe(false)

    // pointerdown inside the viewer (overlay, next button, close button) is
    // not an outside click on the CoS window.
    for (const target of [
      viewer()!,
      viewer()!.querySelector<HTMLElement>('[data-testid="msg-image-viewer-next"]')!,
      viewer()!.querySelector<HTMLElement>('.msg-image-viewer-close')!,
    ]) {
      expect(target).toBeTruthy()
      target.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
      await nextTick()
      expect(chat.state).toBe('open')
      expect(chat.visible).toBe(true)
      expect((root().element as HTMLElement).style.display).toBe('')
    }

    // Clicking × closes only the viewer; the CoS window stays open.
    viewer()!.querySelector<HTMLElement>('.msg-image-viewer-close')!.click()
    await nextTick()
    expect(viewer()).toBeNull()
    expect(chat.state).toBe('open')
    expect(root().attributes('data-cos-chat-state')).toBe('open')

    // Escape also only closes the viewer.
    await images.get('[data-testid="msg-image"]').trigger('click')
    await nextTick()
    expect(viewer()).toBeTruthy()
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await nextTick()
    expect(viewer()).toBeNull()
    expect(chat.state).toBe('open')

    // An outside pointerdown on <body> collapses the empty CoS window to the
    // persistent input bar (feedback #003) — never a full close.
    document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    await nextTick()
    expect(chat.state).toBe('collapsed')
    expect(chat.visible).toBe(true)

    // With a draft, pointerdown inside the viewer must not collapse the bar either.
    chat.setOpen(true)
    await nextTick()
    setEditor(wrapper, '<p>还没发的草稿</p>', '还没发的草稿')
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await nextTick()
    await images.get('[data-testid="msg-image"]').trigger('click')
    await nextTick()
    expect(viewer()).toBeTruthy()
    viewer()!
      .querySelector<HTMLElement>('.msg-image-viewer-close')!
      .dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    await nextTick()
    expect(chat.state).toBe('open')
    viewer()!.querySelector<HTMLElement>('.msg-image-viewer-close')!.click()
    await nextTick()
    expect(viewer()).toBeNull()
    expect(chat.state).toBe('open')

    // An outside <body> pointerdown still collapses to the compact bar.
    document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    await nextTick()
    expect(chat.state).toBe('collapsed')

    images.unmount()
    wrapper.unmount()
  })

  it('opens and focuses the composer with ⌘K / Ctrl+K even while typing, never stealing other typing keys (109)', async () => {
    const { wrapper } = await mountChat({ attachTo: document.body })
    const chat = useCosChatStore()
    chat.hide()
    await nextTick()
    expect(chat.open).toBe(false)

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', metaKey: true, cancelable: true }))
    await nextTick()
    await nextTick()
    expect(chat.open).toBe(true)
    expect(chat.focusNonce).toBe(1)
    expect(document.activeElement).toBe(wrapper.get('[data-testid="chat-composer"]').element)

    // ⌘K from a focused typing target (thread reply input) still opens CoS Chat
    // and moves focus into its composer.
    chat.collapse()
    await nextTick()
    expect(chat.collapsed).toBe(true)
    const threadInput = document.createElement('div')
    threadInput.setAttribute('data-testid', 'thread-panel')
    const replyEditor = document.createElement('div')
    replyEditor.setAttribute('contenteditable', 'true')
    replyEditor.setAttribute('data-testid', 'thread-composer')
    threadInput.appendChild(replyEditor)
    document.body.appendChild(threadInput)
    replyEditor.focus()
    replyEditor.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true, cancelable: true }),
    )
    await nextTick()
    await nextTick()
    expect(chat.open).toBe(true)
    expect(document.activeElement).toBe(wrapper.get('[data-testid="chat-composer"]').element)
    threadInput.remove()

    // ⌘J while typing must still leave the typing target alone.
    chat.collapse()
    await nextTick()
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    editor.dispatchEvent(new KeyboardEvent('keydown', { key: 'j', metaKey: true, bubbles: true, cancelable: true }))
    await nextTick()
    expect(chat.collapsed).toBe(true)

    // Ctrl+K works the same way (non-Mac) and always expands, never closes.
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, cancelable: true }))
    await nextTick()
    expect(chat.open).toBe(true)
  })

  it('does not remount or reload the boss room on route changes and has no member list / thread / close button', async () => {
    const { wrapper, router } = await mountChat({ withRouter: true, path: '/rooms' })
    const before = wrapper.find('[data-testid="cos-chat"]').element
    await router!.push('/projects/p1/playbook')
    await flushPromises()
    expect(wrapper.find('[data-testid="cos-chat"]').element).toBe(before)
    expect(wrapper.find('[data-testid="boss-room"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="thread-panel"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="cos-chat-close"]').exists()).toBe(false)
  })

  it('centers without inline geometry and has no drag/resize handles, title bar or header viewing label', async () => {
    const { wrapper } = await mountChat()
    const chat = wrapper.get('[data-testid="cos-chat"]')
    const element = chat.element as HTMLElement
    // Geometry is stylesheet-driven (fixed, centered): no inline position/size.
    expect(element.style.left).toBe('')
    expect(element.style.top).toBe('')
    expect(element.style.width).toBe('')
    expect(element.style.height).toBe('')
    expect(wrapper.find('[data-testid="cos-chat-drag-handle"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="cos-chat-resize"]').exists()).toBe(false)
    expect(wrapper.find('.cos-chat-head').exists()).toBe(false)
    expect(wrapper.find('.cos-chat-title').exists()).toBe(false)
    expect(wrapper.find('[data-testid="cos-chat-viewing"]').exists()).toBe(false)

    // Pointer gestures neither move nor persist a window position.
    await chat.trigger('pointerdown', { button: 0, clientX: 500, clientY: 100 })
    window.dispatchEvent(new MouseEvent('pointermove', { clientX: 400, clientY: 140 }))
    window.dispatchEvent(new MouseEvent('pointerup'))
    await nextTick()
    expect(element.getAttribute('style') ?? '').not.toContain('left')
    expect(localStorage.getItem('ag.cosChat.window.v1')).toBeNull()
  })
})

describe('CoSChat page context sending and message navigation', () => {
  it('has no 「正在看」 composer page-context UI (134) while keeping its data', async () => {
    const { wrapper } = await mountChat({ withRouter: true, path: '/projects/p1/playbook' })
    // 134: the page-context row/chip/label is gone from the composer.
    expect(wrapper.find('[data-testid="cos-chat-context-chip"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="cos-chat-context-label"]').exists()).toBe(false)
    expect(wrapper.find('.cos-chat-context-row').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('正在看：')
    expect(wrapper.findAll('.cos-chat-viewing')).toHaveLength(0)
    // The CoS composer drops the inner input border (092): only the outer
    // window draws a rounded boundary.
    expect(wrapper.get('.cos-chat-composer .composer').classes()).toContain('composer--borderless')
    // 134: only the display is gone; the view context still tracks the page.
    const context = useViewContextStore()
    expect(context.pageLabel).toBe('Playbook')
    expect(context.viewUrl).toBe('/projects/p1/playbook')
    // The page label is not repeated in the message stream.
    expect(wrapper.findAll('[data-testid="message-item"]')).toHaveLength(0)
  })

  it('always sends viewId/viewUrl with the current route (no cancel) and updates on page change', async () => {
    const { wrapper, router, hub } = await mountChat({
      withRouter: true,
      path: '/projects/p1/issues/issue-11?filter=high#task-1',
      seedIssue: true,
    })
    const context = useViewContextStore()
    expect(context.pageLabel).toBe('#11 断网记账')
    expect(wrapper.find('[data-testid="cos-chat-context-chip"]').exists()).toBe(false)
    expect(context.viewUrl).toBe('/projects/p1/issues/issue-11?filter=high#task-1')

    await typeAndSend(wrapper, '<p>这个先做</p>', '这个先做')
    expect(hub.state.posts).toHaveLength(1)
    expect(hub.state.posts[0]).toMatchObject({
      content: ['这个先做'],
      viewId: context.viewId,
      viewUrl: '/projects/p1/issues/issue-11?filter=high#task-1',
    })

    // 073: no way to drop the context; the next send still carries it.
    await typeAndSend(wrapper, '<p>还是带上下文</p>', '还是带上下文')
    expect(hub.state.posts).toHaveLength(2)
    expect(hub.state.posts[1]).toMatchObject({
      viewId: context.viewId,
      viewUrl: '/projects/p1/issues/issue-11?filter=high#task-1',
    })

    await router!.push('/projects/p1/playbook')
    await flushPromises()
    expect(wrapper.find('[data-testid="cos-chat-context-chip"]').exists()).toBe(false)
    expect(context.pageLabel).toBe('Playbook')
    expect(context.viewUrl).toBe('/projects/p1/playbook')
    await typeAndSend(wrapper, '<p>看 playbook</p>', '看 playbook')
    expect(hub.state.posts).toHaveLength(3)
    expect(hub.state.posts[2]).toMatchObject({ viewId: context.viewId, viewUrl: '/projects/p1/playbook' })
  })

  it('shows 当时在看 only when the site changes, navigates on click without losing draft, and hides it for old messages', async () => {
    const onNavigate = vi.fn()
    const issueUrl = '/projects/p1/issues/issue-11?filter=high#task-1'
    const playbookUrl = '/projects/p1/playbook'
    const { wrapper, router } = await mountChat({
      withRouter: true,
      path: '/rooms',
      props: { onNavigate },
      seedIssue: true,
      messages: [
        {
          id: 'c0',
          seq: 1,
          author: 'cos',
          authorKind: 'cos',
          kind: 'text',
          content: ['旧消息没有 site 记录'],
          ts: '2026-12-26T01:00:00Z',
        },
        {
          id: 'b1',
          seq: 2,
          author: 'boss',
          authorKind: 'boss',
          kind: 'text',
          content: ['这个先做'],
          ts: '2026-12-26T01:00:01Z',
          viewUrl: issueUrl,
        },
        {
          id: 'b2',
          seq: 3,
          author: 'boss',
          authorKind: 'boss',
          kind: 'text',
          content: ['同一页再说一句'],
          ts: '2026-12-26T01:00:02Z',
          viewUrl: issueUrl,
        },
        {
          id: 'c1',
          seq: 4,
          author: 'cos',
          authorKind: 'cos',
          kind: 'text',
          content: ['好，已经改成最高优先级。'],
          ts: '2026-12-26T01:00:03Z',
        },
        {
          id: 'b3',
          seq: 5,
          author: 'boss',
          authorKind: 'boss',
          kind: 'text',
          content: ['看 playbook'],
          ts: '2026-12-26T01:00:04Z',
          viewUrl: playbookUrl,
        },
        {
          id: 'b4',
          seq: 6,
          author: 'boss',
          authorKind: 'boss',
          kind: 'text',
          content: ['还在 playbook'],
          ts: '2026-12-26T01:00:05Z',
          viewUrl: playbookUrl,
        },
        {
          id: 'b5',
          seq: 7,
          author: 'boss',
          authorKind: 'boss',
          kind: 'text',
          content: ['回到 issue 页'],
          ts: '2026-12-26T01:00:06Z',
          viewUrl: issueUrl,
        },
      ],
    })
    const contexts = wrapper.findAll('[data-testid="cos-chat-message-context"]')
    // First viewUrl shows; same-URL repeats hide; page changes show the new site.
    expect(contexts.map((item) => item.attributes('data-view-url'))).toEqual([issueUrl, playbookUrl, issueUrl])
    expect(contexts[0]!.text()).toContain('当时在看 #11 断网记账')
    expect(contexts[1]!.text()).toContain('当时在看 Playbook')

    setEditor(wrapper, '<p>保留中的草稿</p>', '保留中的草稿')
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await nextTick()
    await contexts[0]!.trigger('click')
    expect(onNavigate).toHaveBeenCalledWith(issueUrl)
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('<p>保留中的草稿</p>')
    // Router fallback also pushes the same internal URL when no onNavigate is passed.
    expect(router!.currentRoute.value.fullPath).toBe('/rooms')
  })

  it('records the latest site between messages, including CoS-driven page changes, and skips repeated pages', async () => {
    const { wrapper, router } = await mountChat({
      withRouter: true,
      path: '/projects/p1/playbook',
      seedIssue: true,
    })
    const contexts = () => wrapper.findAll('[data-testid="cos-chat-message-context"]')
    await typeAndSend(wrapper, '<p>同一页第一条</p>', '同一页第一条')
    expect(contexts().map((item) => item.attributes('data-view-url'))).toEqual(['/projects/p1/playbook'])
    expect(contexts()[0]!.text()).toContain('当时在看 Playbook')

    await typeAndSend(wrapper, '<p>同一页第二条</p>', '同一页第二条')
    expect(contexts()).toHaveLength(1)

    // CoS drives the page through page_router (client-side route changes) more
    // than once between messages: only the last site is recorded on the next send.
    await router!.push('/projects/p1/issues/issue-11?filter=high#task-1')
    await flushPromises()
    await router!.push('/projects/p1/docs/prd.board.jsonl#n1')
    await flushPromises()
    await typeAndSend(wrapper, '<p>换页后</p>', '换页后')
    expect(contexts().map((item) => item.attributes('data-view-url'))).toEqual([
      '/projects/p1/playbook',
      '/projects/p1/docs/prd.board.jsonl#n1',
    ])
    expect(contexts()[1]!.text()).toContain('当时在看 文档')
  })
})

describe('CoSChat quotes, busy send, unread and errors', () => {
  it('retains quotes FIFO while collapsed, inserts them once on open, and persists the draft', async () => {
    const { wrapper } = await mountChat()
    const quotes = useChatQuoteStore()
    const chat = useCosChatStore()
    chat.setOpen(false)
    await nextTick()

    quotes.queueQuote({
      projectId: 'p1',
      path: 'prd.board.jsonl',
      nodeId: 'n1',
      text: '第一段原文',
      url: '/projects/p1/docs/prd.board.jsonl#n1',
    })
    quotes.queueQuote({
      projectId: 'p1',
      path: 'prd.board.jsonl',
      nodeId: 'n2',
      text: '第二段原文',
      url: '/projects/p1/docs/prd.board.jsonl#n2',
    })
    await nextTick()
    expect(quotes.pending).toHaveLength(2)
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('')

    chat.setOpen(true)
    await nextTick()
    await flushPromises()
    expect(quotes.pending).toHaveLength(0)
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    expect(editor.innerHTML).toContain('第一段原文')
    expect(editor.innerHTML).toContain('第二段原文')
    expect(editor.innerHTML.indexOf('第一段原文')).toBeLessThan(editor.innerHTML.indexOf('第二段原文'))
    expect(editor.innerHTML).toContain('/projects/p1/docs/prd.board.jsonl#n1')
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toContain('第一段原文')
    const persisted = readRoomDraft('room-boss')
    expect(persisted.html).toContain('第一段原文')
    expect(persisted.reference).toMatchObject({ kind: 'knowledge', projectId: 'p1', nodeId: 'n1' })

    const htmlAfterInsert = editor.innerHTML
    chat.setOpen(false)
    await nextTick()
    chat.setOpen(true)
    await flushPromises()
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe(htmlAfterInsert)
    expect(quotes.pending).toHaveLength(0)
  })

  it('lets the Boss send while CoS is busy without a queued state', async () => {
    const { wrapper, hub } = await mountChat({ agent: { status: 'busy', statusRaw: 'busy' } })
    expect(wrapper.text()).not.toContain('排队中')
    await typeAndSend(wrapper, '<p>先停一下</p>', '先停一下')
    expect(hub.state.posts).toHaveLength(1)
    expect(hub.state.posts[0]).toMatchObject({ content: ['先停一下'] })
  })

  it('accumulates unread CoS replies while collapsed and clears them when opened', async () => {
    const { wrapper } = await mountChat()
    const chat = useCosChatStore()
    const rooms = useRoomsStore()
    chat.setOpen(false)
    await nextTick()
    rooms.applyIncomingMessage({
      roomId: 'room-boss',
      message: {
        id: 'new-cos-1',
        seq: 1,
        author: 'cos-1',
        authorKind: 'cos',
        kind: 'text',
        content: ['新回复一'],
        ts: '2026-12-26T01:00:01Z',
      },
    })
    await nextTick()
    expect(chat.unreadCount).toBe(1)
    expect(wrapper.find('[data-testid="cos-chat-message-context"]').exists()).toBe(false)
    chat.setOpen(true)
    await nextTick()
    expect(chat.unreadCount).toBe(0)
  })

  it('does not mark history loaded after a refresh as unread, but still counts later CoS replies (226)', async () => {
    const { wrapper, hub } = await mountChat({ holdMessages: true })
    const chat = useCosChatStore()
    const rooms = useRoomsStore()
    // Initial run happens before the boss room loads: the watcher must not seed
    // yet, otherwise the history below becomes "new" unread messages.
    expect(chat.state).toBe('collapsed')
    expect(chat.unreadCount).toBe(0)
    expect(rooms.messagesOf('room-boss')).toHaveLength(0)

    hub.state.messages = [
      {
        id: 'hist-1',
        seq: 1,
        author: 'boss',
        authorKind: 'boss',
        kind: 'text',
        content: ['刷新前的提问'],
        ts: '2026-12-26T01:00:01Z',
      },
      {
        id: 'hist-2',
        seq: 2,
        author: 'cos-1',
        authorKind: 'cos',
        kind: 'text',
        content: ['历史回复一'],
        ts: '2026-12-26T01:00:02Z',
      },
      {
        id: 'hist-3',
        seq: 3,
        author: 'cos-1',
        authorKind: 'cos',
        kind: 'text',
        content: ['历史回复二'],
        ts: '2026-12-26T01:00:03Z',
      },
    ]
    hub.state.nextSeq = 3
    hub.releaseMessages()
    await flushPromises()
    await nextTick()

    expect(rooms.messagesOf('room-boss')).toHaveLength(3)
    expect(chat.state).toBe('collapsed')
    expect(chat.unreadCount).toBe(0)
    expect(wrapper.find('[data-testid="cos-chat-message-context"]').exists()).toBe(false)

    // A genuinely new CoS reply after the baseline still counts as unread.
    rooms.applyIncomingMessage({
      roomId: 'room-boss',
      message: {
        id: 'new-cos-1',
        seq: 4,
        author: 'cos-1',
        authorKind: 'cos',
        kind: 'text',
        content: ['刷新后的新回复'],
        ts: '2026-12-26T01:00:04Z',
      },
    })
    await nextTick()
    expect(chat.unreadCount).toBe(1)
    chat.setOpen(true)
    await nextTick()
    expect(chat.unreadCount).toBe(0)
  })

  it('shows the error/offline reason and supports restart plus lightweight model change', async () => {
    const { wrapper, hub } = await mountChat({
      agent: {
        status: 'error',
        statusRaw: 'error',
        lastError: 'turn timeout raw',
        lastErrorKind: 'timeout',
        model: 'model-a',
      },
    })
    const error = wrapper.get('[data-testid="cos-chat-error"]')
    expect(error.text()).toContain('CoS 这一轮超时了')
    expect(error.text()).toContain('turn timeout raw')

    await wrapper.get('[data-testid="cos-chat-restart"]').trigger('click')
    await flushPromises()
    expect(hub.state.restartCalls).toBe(1)
    expect(wrapper.find('[data-testid="cos-chat-error"]').exists()).toBe(false)

    // Make it error again, then switch model through the inline panel.
    const cos = useCoSStore()
    cos.applyAgentPatch({
      status: 'error',
      statusRaw: 'error',
      model: 'model-a',
      lastError: 'model unavailable raw',
      lastErrorKind: 'model_unavailable',
    })
    await nextTick()
    expect(wrapper.get('[data-testid="cos-chat-error"]').text()).toContain('模型 model-a 不可用')
    await wrapper.get('[data-testid="cos-chat-change-model"]').trigger('click')
    expect(wrapper.find('[data-testid="cos-chat-model-panel"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="cos-chat-model-panel"] [data-testid="model-search-input"]').attributes('aria-label')).toBe('搜索 CoS 模型')
    await wrapper.get('[data-testid="cos-chat-model-panel"] [data-testid="model-option"][data-model-id="model-b"]').trigger('click')
    await flushPromises()
    expect(hub.state.patchBodies).toContainEqual({ model: 'model-b' })
    expect(hub.state.restartCalls).toBe(2)
    expect(wrapper.find('[data-testid="cos-chat-error"]').exists()).toBe(false)
  })
})

describe('CoSChat has no document dock specialization (128)', () => {
  it('stays a centered floating window on docs routes across collapse/expand/hide and route changes', async () => {
    const { wrapper, router } = await mountChat({
      withRouter: true,
      path: '/projects/p1/docs/prd.board.jsonl',
    })
    const chat = useCosChatStore()
    chat.setOpen(true)
    await nextTick()
    const chatEl = () => wrapper.get('[data-testid="cos-chat"]')
    const expectCentered = () => {
      expect(chatEl().classes()).not.toContain('is-docked')
      expect(chatEl().attributes('data-cos-chat-docked')).toBeUndefined()
      const style = (chatEl().element as HTMLElement).style
      expect(style.left).toBe('')
      expect(style.right).toBe('')
      expect(style.position).toBe('')
    }
    expectCentered()
    expect(chatEl().attributes('data-cos-chat-state')).toBe('open')

    chat.collapse()
    await nextTick()
    expect(chatEl().attributes('data-cos-chat-state')).toBe('collapsed')
    expectCentered()

    chat.expand()
    await nextTick()
    expect(chatEl().attributes('data-cos-chat-state')).toBe('open')
    expectCentered()

    chat.hide()
    await nextTick()
    expect(chatEl().attributes('data-cos-chat-state')).toBe('hidden')
    expectCentered()
    chat.setOpen(true)
    await nextTick()

    await router!.push('/projects/p1/issues/issue-11')
    await flushPromises()
    expectCentered()
    await router!.push('/projects/p1/docs/prd.board.jsonl')
    await flushPromises()
    expectCentered()
    expect(chatEl().attributes('data-cos-chat-state')).toBe('open')
  })

  it('keeps the collapse geometry, expand/collapse animation, reduced-motion fallback, message gap and removed context/close UI in its styles (003/092/130/134/175)', async () => {
    const { readFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const sfc = readFileSync(resolve(process.cwd(), 'src/components/CoSChat.vue'), 'utf8')
    // The conversation DOM/styles live in the single content component that
    // CoSChat composes; check both sources as one SoC stylesheet.
    const conversationSfc = readFileSync(resolve(process.cwd(), 'src/components/BossConversation.vue'), 'utf8')
    const styles = `${sfc}\n${conversationSfc}`
    // 092: collapsed bar leaves a gap above the viewport bottom (no half-cut).
    expect(sfc).toMatch(/\.cos-chat\.is-collapsed\s*\{[^}]*calc\(50dvh - 100% - 24px\)/)
    // 175/#003: collapse animates the input bar shrink + drop — width/max-width/
    // transform run together with no delay, and the body is hidden outright.
    const collapsedRule = /(?:^|\n)\.cos-chat\.is-collapsed \{([^}]*)\}/.exec(sfc)?.[1] ?? ''
    const collapsedTransition = /transition:\s*([^;]*);/.exec(collapsedRule)?.[1] ?? ''
    expect(collapsedTransition).toMatch(/transform\s+\.24s/)
    expect(collapsedTransition).toMatch(/width\s+\.22s/)
    expect(collapsedTransition).toMatch(/max-width\s+\.22s/)
    expect(collapsedTransition).not.toMatch(/\d+(?:\.\d+)?s\s+\.\d+s/)
    expect(styles).not.toContain('transition-delay')
    const collapsedBodyRule = /(?:^|\n)\.cos-chat-body\.is-collapsed \{([^}]*)\}/.exec(conversationSfc)?.[1] ?? ''
    expect(collapsedBodyRule).toMatch(/display:\s*none/)
    expect(collapsedBodyRule).not.toMatch(/\btransition\s*:/)
    expect(collapsedBodyRule).not.toContain('max-height')
    // 003: expanding animates the same frame (the base window owns the
    // transition too), and the body still switches instantly.
    const baseRule = /(?:^|\n)\.cos-chat \{([^}]*)\}/.exec(sfc)?.[1] ?? ''
    const baseTransition = /transition:\s*([^;]*);/.exec(baseRule)?.[1] ?? ''
    expect(baseTransition).toMatch(/transform\s+\.24s/)
    expect(baseTransition).toMatch(/width\s+\.22s/)
    expect(baseTransition).toMatch(/max-width\s+\.22s/)
    expect(baseTransition).not.toMatch(/\d+(?:\.\d+)?s\s+\.\d+s/)
    const bodyRule = /(?:^|\n)\.cos-chat-body \{([^}]*)\}/.exec(conversationSfc)?.[1] ?? ''
    expect(bodyRule).toMatch(/opacity:\s*1/)
    expect(bodyRule).not.toMatch(/\btransition\s*:/)
    // 003: prefers-reduced-motion degrades the window animation to none.
    const reducedMotion = /@media \(prefers-reduced-motion: reduce\) \{([\s\S]*?)\n\}/.exec(sfc)?.[1] ?? ''
    expect(reducedMotion).toMatch(/\.cos-chat,/)
    expect(reducedMotion).toMatch(/\.cos-chat\.is-collapsed/)
    expect(reducedMotion).toMatch(/transition:\s*none/)
    // 003: the header's rightmost 「-」 button is the only full close.
    expect(sfc).toMatch(/\.cos-chat-minimize \{[^}]*margin-left:\s*auto/)
    expect(sfc).toMatch(/data-testid="cos-chat-minimize"/)
    expect(sfc).toMatch(/aria-label="关闭 CoS 对话窗"/)
    // 003: phones animate the sheet's bottom/left/right geometry and give the
    // 「-」 a 44px hit area; the collapsed bar still clears the MobileNav.
    const phoneBlock = sfc.slice(sfc.indexOf('@media (max-width: 720px)'))
    expect(phoneBlock).toContain('bottom: calc(56px + var(--safe-bottom, 0px) + var(--space-2))')
    expect(phoneBlock).toMatch(/transition:\s*\n\s*bottom \.24s/)
    expect(phoneBlock).toMatch(/\.cos-chat-minimize \{\s*\n\s*width: 44px;\s*\n\s*height: 44px;/)
    // 130: message gap reduced ~1/3 (18px -> 12px between messages + 6px margin).
    expect(conversationSfc).toMatch(/\.cos-chat-timeline\s*\{\s*gap:\s*var\(--space-3\)/)
    expect(conversationSfc).toMatch(/\.cos-chat-timeline :deep\(\.msg\)[^{]*\{[^}]*margin-bottom:\s*var\(--space-1-5\)/)
    // 092: the CoS composer is borderless (outer window owns the single border).
    expect(conversationSfc).toMatch(/<Composer[^>]*\bborderless\b/s)
    // 134: the composer 「正在看」 context UI and 137: the collapsed close button
    // are removed from template and styles.
    expect(styles).not.toContain('cos-chat-context')
    expect(styles).not.toContain('正在看')
    expect(styles).not.toContain('cos-chat-close')
  })
})

describe('Message bubble corner radii (075) and skill tag label (071)', () => {
  it('sharpens the top-left of other-side bubbles and the top-right of Boss bubbles in shared CSS', async () => {
    const { readFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const appCss = readFileSync(resolve(process.cwd(), 'src/styles/app.css'), 'utf8')
    const cosCss = readFileSync(resolve(process.cwd(), 'src/styles/cos.css'), 'utf8')
    expect(appCss).toMatch(
      /\.msg\.boss \.msg-text \{[^}]*border-radius:\s*var\(--radius-lg\) var\(--radius-2\) var\(--radius-lg\) var\(--radius-lg\);/,
    )
    expect(cosCss).toMatch(
      /\.msg\.cos \.msg-text \{[^}]*border-radius:\s*var\(--radius-2\) var\(--radius-7\) var\(--radius-7\) var\(--radius-7\);/,
    )
    expect(cosCss).toMatch(
      /\.boss-timeline \.msg\.cos \.msg-text \{[^}]*border-radius:\s*var\(--radius-2\) var\(--radius-lg\) var\(--radius-lg\) var\(--radius-lg\);/,
    )
  })
})


describe('CoSChat @ person reference and # issue search (108)', () => {
  function seedPeople(): void {
    useAgentsStore().agents = [
      testAgent({ id: 'cos-1', name: 'CoS', role: 'cos' }),
      { id: 'leader-1', name: '小周', role: 'leader', runtime: 'fake', status: 'idle', statusRaw: 'idle' },
      { id: 'niuma-1', name: '阿牛', role: 'niuma', runtime: 'fake', status: 'idle', statusRaw: 'idle', roleTemplate: '财务' },
      { id: 'leader-old', name: '旧周', role: 'leader', runtime: 'fake', status: 'stopped', statusRaw: 'archived' },
    ]
  }

  it('opens @ member candidates (Leader/Niuma, excluding CoS and archived) and keeps # for issues', async () => {
    const { wrapper } = await mountChat()
    seedPeople()
    expect(wrapper.text()).not.toContain('助理 / 文书')
    const composer = wrapper.get('[data-testid="chat-composer"]')

    // @ lists real team members only as plain person-ref tokens (no notifications).
    setEditor(wrapper, '@', '@')
    await composer.trigger('input')
    await flushPromises()
    const listbox = document.body.querySelector('[data-testid="composer-candidates"]') as HTMLElement | null
    expect(listbox).toBeTruthy()
    const options = [...listbox!.querySelectorAll<HTMLElement>('[data-testid="composer-candidate"]')]
    expect(options.map((el) => el.getAttribute('data-candidate-token'))).toEqual(['niuma-1', 'leader-1'])
    for (const option of options) {
      expect(option.getAttribute('data-candidate-type')).toBe('person-ref')
    }
    const text = listbox!.textContent ?? ''
    expect(text).toContain('小周')
    expect(text).toContain('Leader')
    expect(text).toContain('阿牛')
    expect(text).toContain('niuma · 财务')
    expect(text).not.toContain('CoS')
    expect(text).not.toContain('旧周')

    // # opens issue search, never team members (this stub has no issues).
    setEditor(wrapper, '#', '#')
    await composer.trigger('input')
    await flushPromises()
    const issueList = document.body.querySelector('[data-testid="composer-candidates"]') as HTMLElement | null
    expect(issueList).toBeTruthy()
    expect(issueList!.getAttribute('aria-label')).toBe('Issue 候选')
    expect(issueList!.querySelectorAll('[data-testid="composer-candidate"]')).toHaveLength(0)
    expect(issueList!.querySelector('[data-testid="composer-candidates-empty"]')).toBeTruthy()
    expect(issueList!.textContent).not.toContain('小周')
  })

  it('sends "@小周 的模型要改为 xxx" as plain text without any mention notification', async () => {
    const { wrapper, hub } = await mountChat()
    seedPeople()
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    editor.innerHTML = ''
    editor.appendChild(createTokenElement({ type: 'person-ref', id: 'leader-1', label: '小周' }))
    editor.appendChild(document.createTextNode('的模型要改为 xxx'))
    Object.defineProperty(editor, 'innerText', {
      configurable: true,
      get: () => editor.textContent ?? '',
    })
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await flushPromises()
    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()

    expect(hub.state.posts).toHaveLength(1)
    expect(hub.state.posts[0]!.content).toEqual(['@小周 的模型要改为 xxx'])
    expect(hub.state.posts[0]!.mentions).toBeUndefined()
    expect(JSON.stringify(hub.state.posts[0])).not.toContain('leader-1')
  })

  it('sends a chosen # issue token with data.issueRefs so cross-project links resolve', async () => {
    const { wrapper, hub } = await mountChat()
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    editor.innerHTML = ''
    editor.appendChild(
      createTokenElement({ type: 'issue', id: 'p1|issue-11', label: '#11 断网记账' }),
    )
    editor.appendChild(document.createTextNode('看一下'))
    Object.defineProperty(editor, 'innerText', {
      configurable: true,
      get: () => editor.textContent ?? '',
    })
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await flushPromises()
    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()

    expect(hub.state.posts).toHaveLength(1)
    expect(hub.state.posts[0]!.content).toEqual(['#11 看一下'])
    expect(hub.state.posts[0]!.data).toMatchObject({
      issueRefs: [{ number: 11, projectId: 'p1', issueId: 'issue-11', title: '断网记账' }],
    })
  })
})

describe('CoSChat issue references and page-flip records (PRD-04)', () => {
  function seedProjectIssue(
    projectId: string,
    id: string,
    number: number,
    title: string,
    status = 'open',
  ): void {
    const projects = useProjectsStore()
    projects.details = {
      ...projects.details,
      [projectId]: {
        project: { id: projectId, name: '记账本', description: '', status: 'active' },
        issues: [{ id, projectId, number, title, goal: '', status, acceptanceRound: 0 }],
      },
    }
  }

  it('resolves #11 against the current project route in CoS Chat', async () => {
    seedProjectIssue('p1', 'issue-11', 11, '断网记账')
    const { wrapper } = await mountChat({
      withRouter: true,
      path: '/projects/p1/issues/issue-11',
      messages: [
        {
          id: 'c1',
          seq: 1,
          author: 'cos',
          authorKind: 'cos',
          kind: 'text',
          content: ['看 #11'],
          ts: '2026-12-26T01:00:00Z',
        },
      ],
    })
    await flushPromises()
    const link = wrapper.get('[data-testid="issue-ref"]')
    expect(link.text()).toBe('#11')
    expect(link.attributes('href')).toBe('/projects/p1/issues/issue-11')
    expect(link.attributes('title')).toBe('断网记账 · 需求讨论 / 定稿中')
  })

  it('uses a Boss message viewUrl as its project context but keeps CoS messages without context plain', async () => {
    seedProjectIssue('p1', 'issue-11', 11, '断网记账')
    const { wrapper } = await mountChat({
      withRouter: true,
      path: '/rooms',
      messages: [
        {
          id: 'b1',
          seq: 1,
          author: 'boss',
          authorKind: 'boss',
          kind: 'text',
          content: ['这个先做 #11'],
          ts: '2026-12-26T01:00:00Z',
          viewUrl: '/projects/p1/issues/issue-11',
        },
        {
          id: 'c1',
          seq: 2,
          author: 'cos',
          authorKind: 'cos',
          kind: 'text',
          content: ['看 #11'],
          ts: '2026-12-26T01:00:01Z',
        },
      ],
    })
    await flushPromises()
    const items = wrapper.findAll('[data-testid="message-item"]')
    expect(items).toHaveLength(2)
    expect(items[0]!.find('[data-testid="issue-ref"]').attributes('href')).toBe(
      '/projects/p1/issues/issue-11',
    )
    expect(items[1]!.find('[data-testid="issue-ref"]').exists()).toBe(false)
    expect(items[1]!.text()).toContain('看 #11')
  })

  it('shows 打开了 <page> after a page_router push in the chat stream and returns to the previous URL on click', async () => {
    await appRouter.replace('/rooms')
    clearPageSettled()
    const stopSettle = appRouter.afterEach((to) => {
      if (to.fullPath === '/projects/p1/playbook') reportPageSettled(to.fullPath, 'ok')
    })
    const onNavigate = vi.fn()
    const { wrapper } = await mountChat({
      withRouter: true,
      path: '/rooms',
      props: { onNavigate },
      messages: [
        {
          id: 'c1',
          seq: 1,
          author: 'cos',
          authorKind: 'cos',
          kind: 'text',
          content: ['带你看看 playbook'],
          ts: '2026-12-26T01:00:00Z',
        },
      ],
    })
    const pageRouter = usePageRouterStore()
    expect(
      pageRouter.enqueueCommand({ commandId: 'flip-1', action: 'push', to: '/projects/p1/playbook' }),
    ).toBe(true)
    await pageRouter.waitForIdle()
    await flushPromises()
    await nextTick()
    expect(pageRouter.flips).toHaveLength(1)
    const flip = wrapper.get('[data-testid="cos-chat-page-flip"]')
    expect(flip.text()).toContain('打开了 Playbook')
    expect(flip.attributes('data-before-url')).toBe('/rooms')
    expect(flip.attributes('data-after-url')).toBe('/projects/p1/playbook')
    expect(flip.attributes('title')).toContain('/rooms')
    await flip.trigger('click')
    expect(onNavigate).toHaveBeenCalledWith('/rooms')
    stopSettle()
  })

  it('labels agent page flips with the agent name and anchor section (小周 · 模型)', async () => {
    await appRouter.replace('/rooms')
    clearPageSettled()
    const stopSettle = appRouter.afterEach((to) => {
      if (to.fullPath === '/agents/xiaozhou#model') reportPageSettled(to.fullPath, 'ok')
    })
    const anchor = document.createElement('div')
    anchor.id = 'model'
    document.body.appendChild(anchor)
    const { wrapper } = await mountChat({
      withRouter: true,
      path: '/rooms',
      messages: [],
      agents: [
        {
          id: 'xiaozhou',
          name: '小周',
          role: 'leader',
          runtime: 'fake',
          status: 'idle',
          statusRaw: 'idle',
        },
      ],
    })
    const pageRouter = usePageRouterStore()
    pageRouter.enqueueCommand({ commandId: 'flip-agent', action: 'push', to: '/agents/xiaozhou#model' })
    await pageRouter.waitForIdle()
    await flushPromises()
    await nextTick()
    const flip = wrapper.get('[data-testid="cos-chat-page-flip"]')
    expect(flip.text()).toContain('打开了 小周 · 模型')
    stopSettle()
  })

  it('orders a flip between messages by time and ignores current/no-op page_router calls', async () => {
    await appRouter.replace('/rooms')
    clearPageSettled()
    const stopSettle = appRouter.afterEach((to) => {
      if (to.fullPath === '/projects/p1/playbook') reportPageSettled(to.fullPath, 'ok')
    })
    const { wrapper } = await mountChat({
      withRouter: true,
      path: '/rooms',
      messages: [
        {
          id: 'm1',
          seq: 1,
          author: 'cos',
          authorKind: 'cos',
          kind: 'text',
          content: ['之前'],
          ts: '2026-12-26T01:00:00Z',
        },
        {
          id: 'm2',
          seq: 2,
          author: 'cos',
          authorKind: 'cos',
          kind: 'text',
          content: ['之后'],
          ts: '2099-01-01T00:00:00Z',
        },
      ],
    })
    const pageRouter = usePageRouterStore()
    pageRouter.enqueueCommand({ commandId: 'cur', action: 'current', to: '' })
    pageRouter.enqueueCommand({ commandId: 'flip-1', action: 'push', to: '/projects/p1/playbook' })
    pageRouter.enqueueCommand({ commandId: 'flip-same', action: 'push', to: '/projects/p1/playbook' })
    await pageRouter.waitForIdle()
    await flushPromises()
    await nextTick()
    expect(pageRouter.flips).toHaveLength(1)
    const nodes = wrapper.findAll('[data-testid="message-item"], [data-testid="cos-chat-page-flip"]')
    const kinds = nodes.map((node) =>
      node.attributes('data-testid') === 'cos-chat-page-flip'
        ? 'flip'
        : node.attributes('data-message-id'),
    )
    expect(kinds).toEqual(['m1', 'flip', 'm2'])
    stopSettle()
  })
})

describe('CoSChat project switcher header and structured project context (#102)', () => {
  it('renders the header dropdown from the projects store and defaults to the routed project', async () => {
    const { wrapper, router } = await mountChat({
      withRouter: true,
      path: '/projects/p1/playbook',
      projects: [
        testProject({ id: 'p1', name: 'Agent Groups' }),
        testProject({ id: 'p2', name: 'Other Project' }),
      ],
    })
    const header = wrapper.get('[data-testid="cos-chat-project-header"]')
    expect(header.text()).toContain('项目')
    const select = header.get('[data-testid="cos-chat-project-select"]')
    expect(select.findAll('option').map((option) => option.text())).toEqual([
      '不指定项目',
      'Agent Groups',
      'Other Project',
    ])
    expect((select.element as HTMLSelectElement).value).toBe('p1')

    // Follows a route change to another project by default.
    await router!.push('/projects/p2/playbook')
    await flushPromises()
    await nextTick()
    expect((select.element as HTMLSelectElement).value).toBe('p2')
  })

  it('sends the selected project as structured message data and keeps the text clean', async () => {
    const { wrapper, hub } = await mountChat({
      withRouter: true,
      path: '/projects/p1/playbook',
      projects: [
        testProject({ id: 'p1', name: 'Agent Groups' }),
        testProject({ id: 'p2', name: 'Other Project' }),
      ],
    })
    const select = wrapper.get('[data-testid="cos-chat-project-select"]')
    expect((select.element as HTMLSelectElement).value).toBe('p1')
    await select.setValue('p2')
    await nextTick()
    expect((select.element as HTMLSelectElement).value).toBe('p2')

    await typeAndSend(wrapper, '<p>这个先做</p>', '这个先做')
    expect(hub.state.posts).toHaveLength(1)
    expect(hub.state.posts[0]).toMatchObject({
      content: ['这个先做'],
      data: { projectId: 'p2', projectName: 'Other Project' },
    })
    expect(JSON.stringify(hub.state.posts[0])).not.toContain('{project:')
    const bubbles = wrapper.findAll('[data-testid="message-item"]')
    expect(bubbles.at(-1)!.text()).toContain('这个先做')
    expect(bubbles.at(-1)!.text()).not.toContain('{project:')
  })

  it('sends no project context when none is selected, and clearing the select removes it', async () => {
    const { wrapper, hub } = await mountChat({
      withRouter: true,
      path: '/rooms',
      projects: [testProject({ id: 'p1', name: 'Agent Groups' })],
    })
    const select = wrapper.get('[data-testid="cos-chat-project-select"]')
    expect((select.element as HTMLSelectElement).value).toBe('')
    await typeAndSend(wrapper, '<p>没有项目</p>', '没有项目')
    expect(hub.state.posts).toHaveLength(1)
    expect(hub.state.posts[0]).toMatchObject({ content: ['没有项目'] })
    expect(hub.state.posts[0]).not.toHaveProperty('data')

    // A manual pick attaches structured context; clearing it again drops it.
    await select.setValue('p1')
    await nextTick()
    await typeAndSend(wrapper, '<p>有项目</p>', '有项目')
    expect(hub.state.posts).toHaveLength(2)
    expect(hub.state.posts[1]).toMatchObject({
      content: ['有项目'],
      data: { projectId: 'p1', projectName: 'Agent Groups' },
    })

    await select.setValue('')
    await nextTick()
    await typeAndSend(wrapper, '<p>又不选</p>', '又不选')
    expect(hub.state.posts).toHaveLength(3)
    expect(hub.state.posts[2]).toMatchObject({ content: ['又不选'] })
    expect(hub.state.posts[2]).not.toHaveProperty('data')
  })
})

describe('CoS chat <=720 bottom sheet (issue #125 M6)', () => {
  it('renders the scrim only while the chat is open', async () => {
    const { wrapper } = await mountChat()
    const chat = useCosChatStore()
    expect(wrapper.find('[data-testid="cos-chat-scrim"]').exists()).toBe(false)
    chat.setOpen(true)
    await nextTick()
    expect(wrapper.find('[data-testid="cos-chat-scrim"]').exists()).toBe(true)
    chat.collapse(true)
    await nextTick()
    expect(wrapper.find('[data-testid="cos-chat-scrim"]').exists()).toBe(false)
  })

  it('marks .main inert while open on narrow screens only', async () => {
    const main = document.createElement('div')
    main.className = 'main'
    document.body.appendChild(main)
    const original = window.matchMedia
    const stubMatch = (matches: boolean) =>
      ((query: string) => ({
        matches,
        media: query,
        onchange: null,
        addListener: () => {},
        removeListener: () => {},
        addEventListener: () => {},
        removeEventListener: () => {},
        dispatchEvent: () => false,
      })) as unknown as typeof window.matchMedia
    try {
      window.matchMedia = stubMatch(true)
      const { wrapper } = await mountChat()
      const chat = useCosChatStore()
      chat.setOpen(true)
      await nextTick()
      expect((main as HTMLElement & { inert?: boolean }).inert).toBe(true)
      chat.collapse(false)
      await nextTick()
      expect((main as HTMLElement & { inert?: boolean }).inert).toBe(false)

      // Desktop (>720) keeps the floating window: never inert.
      window.matchMedia = stubMatch(false)
      chat.setOpen(true)
      await nextTick()
      expect((main as HTMLElement & { inert?: boolean }).inert ?? false).toBe(false)
      wrapper.unmount()
    } finally {
      window.matchMedia = original
      main.remove()
    }
  })

  it('ships the <=720 bottom-sheet, collapsed-bar clearance and room-clearance CSS', async () => {
    const { readFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const sfc = readFileSync(resolve(process.cwd(), 'src/components/CoSChat.vue'), 'utf8')
    const media = sfc.slice(sfc.indexOf('@media (max-width: 720px)'))
    expect(media).toMatch(
      /\.cos-chat \{[\s\S]*?bottom: 0;[\s\S]*?width: 100%;[\s\S]*?transform: none;[\s\S]*?border-radius: 14px 14px 0 0;/,
    )
    expect(media).toMatch(/padding-bottom:\s*var\(--safe-bottom, 0px\)/)
    expect(media).toMatch(
      /\.cos-chat\.is-collapsed \{[\s\S]*?bottom: calc\(56px \+ var\(--safe-bottom, 0px\) \+ var\(--space-2\)\);/,
    )
    expect(media).toMatch(/\.cos-chat-scrim \{[\s\S]*?z-index: 39;/)
    // The desktop rules stay intact (base .cos-chat keeps its centred box).
    expect(sfc).toMatch(/\.cos-chat \{\s*position: fixed;\s*z-index: 40;\s*top: 50%;\s*left: 50%;/)
    expect(sfc).toMatch(/\.cos-chat\.is-collapsed \{[\s\S]*?z-index: 39;/)

    const css = readFileSync(resolve(process.cwd(), 'src/styles/app.css'), 'utf8')
    expect(css).toMatch(
      /body:has\(\.cos-chat\[data-cos-chat-state="collapsed"\]\) \.leader-page:has\(\.room\) \{\s*padding-bottom: 44px;/,
    )
  })
})

describe('CoSChat remembered project switcher (#134)', () => {
  const projects = [
    testProject({ id: 'p1', name: 'Agent Groups' }),
    testProject({ id: 'p2', name: 'Other Project' }),
  ]
  const selectedValue = (wrapper: VueWrapper): string =>
    (wrapper.get('[data-testid="cos-chat-project-select"]').element as HTMLSelectElement).value

  it('restores the remembered project on mount, overriding the routed default', async () => {
    localStorage.setItem(COS_CHAT_PROJECT_STORAGE_KEY, 'p2')
    const { wrapper } = await mountChat({ withRouter: true, path: '/projects/p1/playbook', projects })
    expect(selectedValue(wrapper)).toBe('p2')
  })

  it('restores 「不指定项目」 as a real choice even on a project route', async () => {
    localStorage.setItem(COS_CHAT_PROJECT_STORAGE_KEY, '')
    const { wrapper } = await mountChat({ withRouter: true, path: '/projects/p1/playbook', projects })
    expect(selectedValue(wrapper)).toBe('')
  })

  it('keeps the routed default when nothing is remembered and remembers every pick', async () => {
    const { wrapper } = await mountChat({ withRouter: true, path: '/projects/p1/playbook', projects })
    const select = wrapper.get('[data-testid="cos-chat-project-select"]')
    expect(selectedValue(wrapper)).toBe('p1')
    expect(localStorage.getItem(COS_CHAT_PROJECT_STORAGE_KEY)).toBeNull()

    await select.setValue('p2')
    await nextTick()
    expect(localStorage.getItem(COS_CHAT_PROJECT_STORAGE_KEY)).toBe('p2')

    await select.setValue('')
    await nextTick()
    expect(localStorage.getItem(COS_CHAT_PROJECT_STORAGE_KEY)).toBe('')
  })

  it('a remembered manual pick survives a remount on a page with no routed project', async () => {
    const first = await mountChat({ withRouter: true, path: '/rooms', projects })
    await first.wrapper.get('[data-testid="cos-chat-project-select"]').setValue('p2')
    await nextTick()
    first.wrapper.unmount()

    const second = await mountChat({ withRouter: true, path: '/rooms', projects })
    expect(selectedValue(second.wrapper)).toBe('p2')
  })

  it('follows an in-app route change and remembers it, but keeps the choice when leaving', async () => {
    const { wrapper, router } = await mountChat({ withRouter: true, path: '/rooms', projects })
    expect(selectedValue(wrapper)).toBe('')

    await router!.push('/projects/p2/playbook')
    await flushPromises()
    await nextTick()
    expect(selectedValue(wrapper)).toBe('p2')
    expect(localStorage.getItem(COS_CHAT_PROJECT_STORAGE_KEY)).toBe('p2')

    await router!.push('/rooms')
    await flushPromises()
    await nextTick()
    expect(selectedValue(wrapper)).toBe('p2')
  })

  it('falls back to the routed default and drops a remembered project that no longer exists', async () => {
    localStorage.setItem(COS_CHAT_PROJECT_STORAGE_KEY, 'p-gone')
    const { wrapper } = await mountChat({ withRouter: true, path: '/projects/p1/playbook', projects })
    expect(selectedValue(wrapper)).toBe('p1')
    expect(localStorage.getItem(COS_CHAT_PROJECT_STORAGE_KEY)).toBeNull()
  })

  it('keeps working (without persisting) when storage throws', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('storage disabled')
    })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('storage disabled')
    })
    const { wrapper } = await mountChat({ withRouter: true, path: '/projects/p1/playbook', projects })
    const select = wrapper.get('[data-testid="cos-chat-project-select"]')
    expect(selectedValue(wrapper)).toBe('p1')
    await select.setValue('p2')
    await nextTick()
    expect(selectedValue(wrapper)).toBe('p2')
  })
})
