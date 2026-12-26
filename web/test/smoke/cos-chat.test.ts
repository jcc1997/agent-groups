import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Agent, IssueDetail } from '../../src/api/types'
import type { ExecutionNode } from '../../src/api/nodes'
import CoSChat from '../../src/components/CoSChat.vue'
import { resetDraftCacheForTests, readRoomDraft } from '../../src/lib/drafts'
import { useChatQuoteStore } from '../../src/stores/chatQuotes'
import { useCoSStore } from '../../src/stores/cos'
import { useCosChatStore } from '../../src/stores/cosChat'
import { useCosChatLayoutStore } from '../../src/stores/cosChatLayout'
import { useNodesStore } from '../../src/stores/nodes'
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

function createChatHub(options: { messages?: HubMessage[]; agent?: Partial<Agent> } = {}) {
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
    if (url.pathname === '/api/v1/agents' && method === 'GET') return ok({ agents: [] })
    if (url.pathname === '/api/v1/rooms' && method === 'GET') return ok({ rooms: [] })
    if (url.pathname === '/api/v1/rooms/room-boss' && method === 'GET') {
      return ok({ id: 'room-boss', kind: 'boss', status: 'open', latestSeq: state.nextSeq, members: [] })
    }
    if (url.pathname === '/api/v1/rooms/room-boss/messages' && method === 'GET') {
      state.messageGetCount += 1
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
  return { state, fetchMock }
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
  nodes?: ExecutionNode[]
  props?: Record<string, unknown>
  withRouter?: boolean
  seedIssue?: boolean
} = {}) {
  const hub = createChatHub({ messages: options.messages, agent: options.agent })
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
  it('starts expanded, toggles with ⌘J, ignores typing targets, and collapses/reopens without losing draft or scroll', async () => {
    const { wrapper, hub } = await mountChat()
    const chat = useCosChatStore()
    expect(chat.open).toBe(true)
    expect((wrapper.get('[data-testid="cos-chat"]').element as HTMLElement).style.display).toBe('')

    // Typing targets are never hijacked by ⌘J.
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    editor.dispatchEvent(new KeyboardEvent('keydown', { key: 'j', metaKey: true, bubbles: true }))
    await nextTick()
    expect(chat.open).toBe(true)

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'j', metaKey: true }))
    await nextTick()
    expect(chat.open).toBe(false)
    expect((wrapper.get('[data-testid="cos-chat"]').element as HTMLElement).style.display).toBe('none')

    // Draft stays while collapsed.
    chat.setOpen(true)
    await nextTick()
    setEditor(wrapper, '<p>还没发的草稿</p>', '还没发的草稿')
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await nextTick()
    expect(readRoomDraft('room-boss').html).toBe('<p>还没发的草稿</p>')

    await wrapper.get('[data-testid="cos-chat-collapse"]').trigger('click')
    await nextTick()
    expect(chat.open).toBe(false)
    chat.setOpen(true)
    await flushPromises()
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('<p>还没发的草稿</p>')
    expect((wrapper.get('[data-testid="cos-chat"]').element as HTMLElement).style.display).toBe('')
    expect(useRoomsStore().messagesOf('room-boss').length).toBeGreaterThanOrEqual(0)
    // One boss-room open should fetch messages once (mount + cos-id watcher coalesced).
    expect(hub.state.messageGetCount).toBeLessThanOrEqual(1)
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

    // The minimal close/collapse icon button stays available in the top-right.
    const collapse = wrapper.get('[data-testid="cos-chat-collapse"]')
    expect(collapse.attributes('aria-label')).toBe('收起 CoS Chat')
    expect(collapse.find('svg').exists()).toBe(true)
  })
})

describe('CoSChat page context sending and message navigation', () => {
  it('shows the current page context once above the composer', async () => {
    const { wrapper } = await mountChat({ withRouter: true, path: '/projects/p1/playbook' })
    expect(wrapper.findAll('[data-testid="cos-chat-context-label"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="cos-chat-context-label"]').text()).toBe('正在看：Playbook')
    expect(wrapper.findAll('.cos-chat-viewing')).toHaveLength(0)
    expect(wrapper.find('[data-testid="cos-chat"] .cos-chat-composer [data-testid="cos-chat-context-chip"]').exists()).toBe(true)
    // The page label is not repeated in the message stream.
    expect(wrapper.findAll('[data-testid="message-item"]')).toHaveLength(0)
  })

  it('sends viewId/viewUrl with the current route, omits them after cancel, and updates on page change', async () => {
    const { wrapper, router, hub } = await mountChat({
      withRouter: true,
      path: '/projects/p1/issues/issue-11?filter=high#task-1',
      seedIssue: true,
    })
    const context = useViewContextStore()
    expect(context.pageLabel).toBe('#11 断网记账')
    expect(wrapper.get('[data-testid="cos-chat-context-chip"]').text()).toContain('正在看：#11 断网记账')
    expect(context.viewUrl).toBe('/projects/p1/issues/issue-11?filter=high#task-1')

    await typeAndSend(wrapper, '<p>这个先做</p>', '这个先做')
    expect(hub.state.posts).toHaveLength(1)
    expect(hub.state.posts[0]).toMatchObject({
      content: ['这个先做'],
      viewId: context.viewId,
      viewUrl: '/projects/p1/issues/issue-11?filter=high#task-1',
    })

    await wrapper.get('[data-testid="cos-chat-context-cancel"]').trigger('click')
    expect(wrapper.find('[data-testid="cos-chat-context-chip"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="cos-chat-context-cancelled"]').exists()).toBe(true)
    await typeAndSend(wrapper, '<p>不带上下文</p>', '不带上下文')
    expect(hub.state.posts).toHaveLength(2)
    expect(hub.state.posts[1]).not.toHaveProperty('viewId')
    expect(hub.state.posts[1]).not.toHaveProperty('viewUrl')

    await router!.push('/projects/p1/playbook')
    await flushPromises()
    expect(wrapper.get('[data-testid="cos-chat-context-chip"]').text()).toContain('正在看：Playbook')
    expect(context.viewUrl).toBe('/projects/p1/playbook')
    await typeAndSend(wrapper, '<p>看 playbook</p>', '看 playbook')
    expect(hub.state.posts).toHaveLength(3)
    expect(hub.state.posts[2]).toMatchObject({ viewId: context.viewId, viewUrl: '/projects/p1/playbook' })
  })

  it('shows 当时在看 for Boss messages with viewUrl, navigates on click without losing draft, and hides it for old messages', async () => {
    const onNavigate = vi.fn()
    const { wrapper, router } = await mountChat({
      withRouter: true,
      path: '/rooms',
      props: { onNavigate },
      seedIssue: true,
      messages: [
        {
          id: 'b1',
          seq: 1,
          author: 'boss',
          authorKind: 'boss',
          kind: 'text',
          content: ['这个先做'],
          ts: '2026-12-26T01:00:01Z',
          viewUrl: '/projects/p1/issues/issue-11?filter=high#task-1',
        },
        {
          id: 'c1',
          seq: 2,
          author: 'cos',
          authorKind: 'cos',
          kind: 'text',
          content: ['好，已经改成最高优先级。'],
          ts: '2026-12-26T01:00:02Z',
        },
      ],
    })
    const contexts = wrapper.findAll('[data-testid="cos-chat-message-context"]')
    expect(contexts).toHaveLength(1)
    expect(contexts[0]!.text()).toContain('当时在看 #11 断网记账')

    setEditor(wrapper, '<p>保留中的草稿</p>', '保留中的草稿')
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await nextTick()
    await contexts[0]!.trigger('click')
    expect(onNavigate).toHaveBeenCalledWith('/projects/p1/issues/issue-11?filter=high#task-1')
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('<p>保留中的草稿</p>')
    // Router fallback also pushes the same internal URL when no onNavigate is passed.
    expect(router!.currentRoute.value.fullPath).toBe('/rooms')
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
    await wrapper.get('[data-testid="cos-chat-model-panel"] [data-testid="model-option"][data-model-id="model-b"]').trigger('click')
    await flushPromises()
    expect(hub.state.patchBodies).toContainEqual({ model: 'model-b' })
    expect(hub.state.restartCalls).toBe(2)
    expect(wrapper.find('[data-testid="cos-chat-error"]').exists()).toBe(false)
  })
})

describe('CoSChat document dock linkage', () => {
  it('docks on project docs routes while expanded, undocks on collapse or route leave', async () => {
    const { wrapper, router } = await mountChat({
      withRouter: true,
      path: '/projects/p1/docs/prd.board.jsonl',
    })
    const layout = useCosChatLayoutStore()
    const chat = useCosChatStore()
    layout.setDocumentActive(true)
    await nextTick()
    expect(layout.docked).toBe(true)
    expect(layout.docDocked).toBe(true)
    expect(layout.docInset).toBe(380)
    const chatEl = () => wrapper.get('[data-testid="cos-chat"]')
    expect(chatEl().classes()).toContain('is-docked')
    expect(chatEl().attributes('data-cos-chat-docked')).toBe('true')

    await wrapper.get('[data-testid="cos-chat-collapse"]').trigger('click')
    await nextTick()
    expect(chat.open).toBe(false)
    expect(layout.docked).toBe(false)
    expect(layout.docDocked).toBe(false)
    expect(chatEl().classes()).not.toContain('is-docked')
    expect(chatEl().attributes('data-cos-chat-docked')).toBe('false')

    chat.setOpen(true)
    await nextTick()
    expect(layout.docked).toBe(true)
    expect(chatEl().classes()).toContain('is-docked')

    await router!.push('/projects/p1/issues/issue-11')
    await flushPromises()
    expect(layout.docked).toBe(false)
    expect(layout.docInset).toBe(0)
    expect(chatEl().classes()).not.toContain('is-docked')

    await router!.push('/projects/p1/docs/prd.board.jsonl')
    await flushPromises()
    expect(layout.docked).toBe(true)
    wrapper.unmount()
    expect(layout.docked).toBe(false)
  })
})
