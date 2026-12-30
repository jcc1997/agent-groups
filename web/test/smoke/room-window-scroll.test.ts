import { computed, defineComponent, h, nextTick, effectScope, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, useRoute, useRouter } from 'vue-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { listMessages } from '../../src/api/rooms'
import BossConversation from '../../src/components/BossConversation.vue'
import DesktopLeaderPage from '../../src/components/leader/DesktopLeaderPage.vue'
import { useBossRoom, useLeaderRoom } from '../../src/composables/useLeaderRoom'
import { useChatScroll } from '../../src/composables/useChatScroll'
import { resetDraftCacheForTests } from '../../src/lib/drafts'
import { resetOutboxCacheForTests } from '../../src/lib/outbox'
import { useEventsStore } from '../../src/stores/events'
import { createPageRouter } from '../../src/lib/pageRouter'
import { clearPageSettled } from '../../src/lib/pageSettled'
import { viewRouteFromRouter } from '../../src/router'
import { useRoomsStore } from '../../src/stores/rooms'
import type { LeaderMessage } from '../../src/lib/leaderView'
import type { CoS, Route } from '../../src/types'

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

interface HubRow {
  id: string
  seq: number
  author: string
  authorKind: string
  kind: string
  content: string[]
  threadRootId?: string
}

function row(seq: number, over: Partial<HubRow> = {}): HubRow {
  return {
    id: `msg-${seq}`,
    seq,
    author: 'leader-1',
    authorKind: 'leader',
    kind: 'text',
    content: [`message ${seq}`],
    ...over,
  }
}
function rows(from: number, to: number): HubRow[] {
  const out: HubRow[] = []
  for (let seq = from; seq <= to; seq += 1) out.push(row(seq))
  return out
}

function hub(rowsAll: HubRow[], options: { unreadFromSeq?: number } = {}) {
  return vi.fn(async (input: string) => {
    const parsed = new URL(input, 'http://localhost')
    const limit = Number(parsed.searchParams.get('limit') ?? 50)
    const afterRaw = parsed.searchParams.get('afterSeq')
    const beforeRaw = parsed.searchParams.get('beforeSeq')
    const aroundSeqRaw = parsed.searchParams.get('aroundSeq')
    const aroundMessageId = parsed.searchParams.get('aroundMessageId')
    let page: HubRow[]
    if (aroundMessageId) {
      if (aroundMessageId === 'missing') {
        page = []
      } else {
        const anchor = rowsAll.find((item) => item.id === aroundMessageId)
        const seq = anchor?.seq ?? 0
        page = rowsAll.filter((item) => item.seq >= Math.max(1, seq - 25) && item.seq <= seq + 25).slice(0, limit)
      }
    } else if (aroundSeqRaw !== null) {
      const seq = Number(aroundSeqRaw)
      page = rowsAll.filter((item) => item.seq >= Math.max(1, seq - 25) && item.seq <= seq + 25).slice(0, limit)
    } else if (beforeRaw !== null) {
      page = rowsAll.filter((item) => item.seq < Number(beforeRaw)).slice(-limit)
    } else if (afterRaw !== null && Number(afterRaw) > 0) {
      page = rowsAll.filter((item) => item.seq > Number(afterRaw)).slice(0, limit)
    } else {
      page = rowsAll.slice(-limit)
    }
    return ok({
      messages: page,
      latestSeq: rowsAll.at(-1)?.seq ?? 0,
      ...(options.unreadFromSeq !== undefined ? { unreadFromSeq: options.unreadFromSeq } : {}),
    })
  })
}

function messageUrls(fetchMock: ReturnType<typeof vi.fn>): URL[] {
  return fetchMock.mock.calls
    .map(([url]) => String(url))
    .filter((url) => url.includes('/messages'))
    .map((url) => new URL(url, 'http://localhost'))
}

describe('listMessages T7 positional query params', () => {
  it('sends only supplied positional params and parses unreadFromSeq', async () => {
    const fetchMock = vi.fn(async () => ok({ messages: [], latestSeq: 0, unreadFromSeq: 7 }))
    vi.stubGlobal('fetch', fetchMock)
    const page = await listMessages('room-1', { beforeSeq: 51, limit: 50 })
    expect(page.unreadFromSeq).toBe(7)
    let parsed = messageUrls(fetchMock)[0]!
    expect(parsed.pathname).toBe('/api/v1/rooms/room-1/messages')
    expect(parsed.searchParams.get('beforeSeq')).toBe('51')
    expect(parsed.searchParams.get('limit')).toBe('50')
    expect(parsed.searchParams.has('afterSeq')).toBe(false)
    expect(parsed.searchParams.has('aroundSeq')).toBe(false)
    expect(parsed.searchParams.has('aroundMessageId')).toBe(false)
    expect(parsed.searchParams.has('threadRootId')).toBe(false)

    await listMessages('room-1', {
      afterSeq: 0,
      aroundMessageId: 'msg-9',
      threadRootId: 'root-1',
      limit: 51,
    })
    parsed = messageUrls(fetchMock)[1]!
    expect(parsed.searchParams.has('afterSeq')).toBe(false)
    expect(parsed.searchParams.get('aroundMessageId')).toBe('msg-9')
    expect(parsed.searchParams.get('threadRootId')).toBe('root-1')
    expect(parsed.searchParams.get('limit')).toBe('51')
    expect(parsed.searchParams.has('beforeSeq')).toBe(false)
  })

  it('sends afterSeq and aroundSeq when supplied', async () => {
    const fetchMock = vi.fn(async () => ok({ messages: [], latestSeq: 0 }))
    vi.stubGlobal('fetch', fetchMock)
    await listMessages('room-1', { afterSeq: 120 })
    await listMessages('room-1', { aroundSeq: 80 })
    const [after, around] = messageUrls(fetchMock)
    expect(after!.searchParams.get('afterSeq')).toBe('120')
    expect(after!.searchParams.get('limit')).toBe('50')
    expect(around!.searchParams.get('aroundSeq')).toBe('80')
    expect(around!.searchParams.has('afterSeq')).toBe(false)
  })
})

describe('rooms store message windows (50 per page)', () => {
  it('opens on the newest 50 with unreadFromSeq and pages earlier via beforeSeq', async () => {
    const all = rows(1, 200)
    const fetchMock = hub(all, { unreadFromSeq: 160 })
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    rooms.upsertRoom({ id: 'room-1', kind: 'leader', status: 'open', latestSeq: 200, members: [] })

    await rooms.loadMessages('room-1')
    const first = messageUrls(fetchMock)[0]!
    expect(first.searchParams.has('afterSeq')).toBe(false)
    expect(first.searchParams.has('beforeSeq')).toBe(false)
    expect(first.searchParams.get('limit')).toBe('50')
    expect(rooms.messagesOf('room-1').map((m) => m.seq)).toEqual(rows(151, 200).map((r) => r.seq))
    expect(rooms.hasEarlierMessages('room-1')).toBe(true)
    expect(rooms.hasLaterMessages('room-1')).toBe(false)
    expect(rooms.unreadFromSeqOf('room-1')).toBe(160)
    expect(rooms.latestSeqOf('room-1')).toBe(200)

    await rooms.loadEarlier('room-1')
    const second = messageUrls(fetchMock)[1]!
    expect(second.searchParams.get('beforeSeq')).toBe('151')
    expect(second.searchParams.get('limit')).toBe('50')
    expect(second.searchParams.has('afterSeq')).toBe(false)
    expect(rooms.messagesOf('room-1').map((m) => m.seq)).toEqual(rows(101, 200).map((r) => r.seq))
    expect(rooms.latestSeqOf('room-1')).toBe(200)
  })

  it('stops asking for earlier history when a page is short', async () => {
    const all = rows(1, 120)
    const fetchMock = hub(all)
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    rooms.upsertRoom({ id: 'room-1', kind: 'leader', status: 'open', latestSeq: 120, members: [] })
    await rooms.loadMessages('room-1')
    expect(rooms.messagesOf('room-1').at(0)?.seq).toBe(71)

    await rooms.loadEarlier('room-1') // 21..70 (50)
    expect(rooms.hasEarlierMessages('room-1')).toBe(true)
    await rooms.loadEarlier('room-1') // 1..20 (short)
    expect(rooms.messagesOf('room-1').at(0)?.seq).toBe(1)
    expect(rooms.hasEarlierMessages('room-1')).toBe(false)
    const calls = messageUrls(fetchMock).length
    await rooms.loadEarlier('room-1')
    expect(messageUrls(fetchMock).length).toBe(calls)
  })

  it('loadAround replaces the window with both-side bounds; loadAfter appends and keeps local pending', async () => {
    const all = rows(1, 200)
    const fetchMock = hub(all)
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    rooms.upsertRoom({ id: 'room-1', kind: 'leader', status: 'open', latestSeq: 200, members: [] })
    await rooms.loadMessages('room-1')

    const found = await rooms.loadAround('room-1', { messageId: 'msg-100' })
    expect(found).toBe(true)
    const aroundCall = messageUrls(fetchMock)[1]!
    expect(aroundCall.searchParams.get('aroundMessageId')).toBe('msg-100')
    expect(aroundCall.searchParams.get('limit')).toBe('51')
    expect(rooms.messagesOf('room-1')[0]?.seq).toBe(75)
    expect(rooms.messagesOf('room-1').at(-1)?.seq).toBe(125)
    expect(rooms.earliestSeqOf('room-1')).toBe(75)
    expect(rooms.latestSeqOf('room-1')).toBe(125)
    expect(rooms.hasEarlierMessages('room-1')).toBe(true)
    expect(rooms.hasLaterMessages('room-1')).toBe(true)

    // Optimistic tail must survive a window append.
    rooms.messagesByRoom['room-1'].push({
      id: 'local_pending',
      seq: 0,
      author: 'boss',
      authorName: '你',
      kind: 'text',
      content: ['pending'],
      data: {},
      pending: true,
      clientRequestId: 'local-1',
      ts: new Date().toISOString(),
    })
    await rooms.loadAfter('room-1', { limit: 50 })
    const afterCall = messageUrls(fetchMock)[2]!
    expect(afterCall.searchParams.get('afterSeq')).toBe('125')
    expect(afterCall.searchParams.get('limit')).toBe('50')
    expect(rooms.messagesOf('room-1').some((m) => m.id === 'local_pending')).toBe(true)
    expect(rooms.messagesOf('room-1').some((m) => m.seq === 126)).toBe(true)
    expect(rooms.latestSeqOf('room-1')).toBe(175)
    expect(rooms.hasLaterMessages('room-1')).toBe(true)

    // Missing anchor returns false and leaves the window untouched.
    const before = rooms.messagesOf('room-1').map((m) => m.id)
    expect(await rooms.loadAround('room-1', { messageId: 'missing' })).toBe(false)
    expect(rooms.messagesOf('room-1').map((m) => m.id)).toEqual(before)
  })
})

class FakeResizeObserver {
  static instances: FakeResizeObserver[] = []
  observed: Element[] = []
  private cb: ResizeObserverCallback
  constructor(cb: ResizeObserverCallback) {
    this.cb = cb
    FakeResizeObserver.instances.push(this)
  }
  observe(target: Element): void {
    this.observed.push(target)
  }
  unobserve(): void {}
  disconnect(): void {}
  trigger(): void {
    this.cb([], this as unknown as ResizeObserver)
  }
}

const ScrollHarness = defineComponent({
  props: {
    count: { type: Number, required: true },
    lastId: { type: String, default: undefined },
    hasEarlier: Boolean,
    loadingEarlier: Boolean,
    loadEarlier: Function,
  },
  setup(props, { expose }) {
    const scroll = useChatScroll({
      count: () => props.count,
      lastId: () => props.lastId,
      hasEarlier: () => props.hasEarlier,
      loadingEarlier: () => props.loadingEarlier,
      loadEarlier: () => props.loadEarlier?.(),
    })
    expose({ scroll })
    return () =>
      h('div', { ref: scroll.el, onScroll: scroll.onScroll, 'data-testid': 'scroller' }, [
        h('div', { 'data-testid': 'content' }, `count=${props.count}`),
      ])
  },
})

function setupScrollHarness(initial: {
  count: number
  lastId?: string
  hasEarlier?: boolean
  loadingEarlier?: boolean
  loadEarlier?: () => void
}) {
  const wrapper = mount(ScrollHarness, {
    props: { hasEarlier: false, loadingEarlier: false, ...initial },
    attachTo: document.body,
  })
  const element = wrapper.get('[data-testid="scroller"]').element as HTMLElement
  const metrics = { scrollHeight: initial.count * 50 }
  let scrollTop = 0
  Object.defineProperty(element, 'clientHeight', { configurable: true, get: () => 200 })
  Object.defineProperty(element, 'scrollHeight', { configurable: true, get: () => metrics.scrollHeight })
  Object.defineProperty(element, 'scrollTop', {
    configurable: true,
    get: () => scrollTop,
    set: (value: number) => {
      scrollTop = Math.max(0, Math.min(value, metrics.scrollHeight - 200))
    },
  })
  const scroll = (wrapper.vm as unknown as { scroll: ReturnType<typeof useChatScroll> }).scroll
  scroll.resetToBottom()
  return { wrapper, element, metrics, scroll, scrollTop: () => scrollTop }
}

describe('useChatScroll T12 behaviours', () => {
  beforeEach(() => {
    FakeResizeObserver.instances = []
    vi.stubGlobal('ResizeObserver', FakeResizeObserver)
  })

  it('keeps the bottom on content height changes, and does not move old reading positions', async () => {
    const { wrapper, element, metrics, scrollTop } = setupScrollHarness({ count: 20, lastId: 'm20' })
    await nextTick()
    await flushPromises()
    const observer = FakeResizeObserver.instances[0]
    expect(observer).toBeTruthy()
    expect(observer!.observed).toContain(element)
    expect(scrollTop()).toBe(20 * 50 - 200)

    metrics.scrollHeight += 150
    observer!.trigger()
    await nextTick()
    expect(scrollTop()).toBe(metrics.scrollHeight - 200)

    // Reading older history: a height change leaves the viewport alone.
    element.scrollTop = 300
    await wrapper.get('[data-testid="scroller"]').trigger('scroll')
    expect(scrollTop()).toBe(300)
    metrics.scrollHeight += 120
    observer!.trigger()
    await nextTick()
    expect(scrollTop()).toBe(300)
  })

  it('triggers loadEarlier within one screen of the top', async () => {
    const loadEarlier = vi.fn()
    const { wrapper, element } = setupScrollHarness({
      count: 30,
      lastId: 'm30',
      hasEarlier: true,
      loadEarlier,
    })
    await nextTick()
    // 150px from top is inside the 200px (one-screen) threshold, not inside 80px.
    element.scrollTop = 150
    await wrapper.get('[data-testid="scroller"]').trigger('scroll')
    expect(loadEarlier).toHaveBeenCalledTimes(1)
  })
})


// Generous default: these DOM checks can starve for seconds when the shared
// machine is under load (load 20-40); 1.5s produced "waitFor timed out" flakes.
function waitFor(check: () => boolean, timeoutMs = 8000): Promise<void> {
  const started = Date.now()
  return new Promise((resolve, reject) => {
    const tick = async () => {
      try {
        if (check()) return resolve()
      } catch {
        // keep waiting while the DOM catches up
      }
      if (Date.now() - started > timeoutMs) return reject(new Error('waitFor timed out'))
      await new Promise((r) => setTimeout(r, 10))
      await flushPromises()
      void tick()
    }
    void tick()
  })
}

const cos: CoS = {
  id: 'sec_1',
  name: 'CoS',
  runtime: 'dsh',
  skills: [],
  status: 'idle',
  messages: [],
}

function message(seq: number): LeaderMessage {
  return { id: `m-${seq}`, from: 'cos', name: 'CoS', text: `message ${seq}`, seq }
}

function messages(count: number): LeaderMessage[] {
  return Array.from({ length: count }, (_, index) => message(index + 1))
}

function messagePage(
  all: HubRow[],
  query: URLSearchParams,
  unreadFromSeq?: number,
): Response {
  const limit = Number(query.get('limit') ?? 50)
  const beforeRaw = query.get('beforeSeq')
  const afterRaw = query.get('afterSeq')
  const aroundSeqRaw = query.get('aroundSeq')
  const aroundMessageId = query.get('aroundMessageId')
  let page: HubRow[]
  if (aroundMessageId) {
    const anchor = all.find((item) => item.id === aroundMessageId)
    if (!anchor) page = []
    else page = all.filter((item) => item.seq >= Math.max(1, anchor.seq - 25) && item.seq <= anchor.seq + 25).slice(0, limit)
  } else if (aroundSeqRaw !== null) {
    const seq = Number(aroundSeqRaw)
    page = all.filter((item) => item.seq >= Math.max(1, seq - 25) && item.seq <= seq + 25).slice(0, limit)
  } else if (beforeRaw !== null) {
    page = all.filter((item) => item.seq < Number(beforeRaw)).slice(-limit)
  } else if (afterRaw !== null && Number(afterRaw) > 0) {
    page = all.filter((item) => item.seq > Number(afterRaw)).slice(0, limit)
  } else {
    page = all.slice(-limit)
  }
  return ok({
    messages: page,
    latestSeq: all.at(-1)?.seq ?? 0,
    ...(unreadFromSeq !== undefined ? { unreadFromSeq } : {}),
  })
}

function leaderPageFetch(all: HubRow[], options: { unreadFromSeq?: number } = {}) {
  return vi.fn(async (input: string) => {
    const url = new URL(String(input), 'http://localhost')
    const path = url.pathname
    if (path === '/api/v1/rooms/room-1/messages') return messagePage(all, url.searchParams, options.unreadFromSeq)
    if (path === '/api/v1/rooms/room-1') {
      return ok({
        // Team room: ?thread= wins over #msg- there (Leader rooms ignore thread).
        room: { id: 'room-1', kind: 'office', status: 'open', latestSeq: all.at(-1)?.seq ?? 0, agentId: 'leader-1' },
        latestSeq: all.at(-1)?.seq ?? 0,
        members: ['boss', 'cos', 'leader-1'],
      })
    }
    if (path === '/api/v1/rooms') {
      return ok({
        rooms: [
          {
            id: 'room-1',
            kind: 'office',
            agentId: 'leader-1',
            status: 'open',
            latestSeq: all.at(-1)?.seq ?? 0,
            members: ['boss', 'cos', 'leader-1'],
          },
        ],
      })
    }
    if (path === '/api/v1/agents') {
      return ok({
        agents: [
          {
            id: 'leader-1',
            name: '小周',
            role: 'leader',
            runtime: 'dsh',
            status: 'idle',
            directRoomId: 'room-1',
          },
        ],
      })
    }
    if (path.startsWith('/api/v1/agents/leader-1/rooms')) return ok({ rooms: [] })
    if (path === '/api/v1/cos') {
      return ok({
        agent: { id: 'cos', name: 'CoS', role: 'cos', runtime: 'dsh', status: 'idle' },
        roomId: 'boss-room',
        currentRoomId: 'boss-room',
      })
    }
    if (path === '/api/v1/sites') return ok({ sites: [] })
    if (path === '/api/v1/skills') return ok({ skills: [] })
    if (path === '/api/v1/nodes') return ok({ nodes: [] })
    if (path === '/api/v1/meta') return ok({ runtimes: [] })
    return ok({})
  })
}

function leaderRouteWithHash(hash?: string, thread?: string): Route {
  return {
    name: 'leader',
    leaderId: 'room-1',
    room: 'direct',
    ...(hash ? { hash } : {}),
    ...(thread ? { thread } : {}),
  }
}

describe('message hash deep links (#msg-{id})', () => {
  beforeEach(() => {
    resetDraftCacheForTests()
    resetOutboxCacheForTests()
    vi.stubGlobal('fetch', leaderPageFetch(rows(1, 100)))
  })

  it('scrolls and flashes an in-window target, reacts to hash changes, and lets ?thread= win', async () => {
    const original = Element.prototype.scrollIntoView
    const scrollSpy = vi.fn()
    Element.prototype.scrollIntoView = scrollSpy
    const wrapper = mount(DesktopLeaderPage, {
      attachTo: document.body,
      props: { route: leaderRouteWithHash('#msg-msg-80'), onNavigate: vi.fn() },
    })
    try {
      await waitFor(() => wrapper.find('[data-message-id="msg-80"]').exists())
      await waitFor(() => wrapper.find('[data-message-id="msg-80"]').classes().includes('is-msg-target'))
      expect(wrapper.find('#msg-msg-80').exists()).toBe(true)
      expect(scrollSpy).toHaveBeenCalledWith({ behavior: 'smooth', block: 'center' })

      // External hash change (back/forward or a new link): move to another loaded message.
      scrollSpy.mockClear()
      await wrapper.setProps({ route: leaderRouteWithHash('#msg-msg-60') })
      await waitFor(() => wrapper.find('[data-message-id="msg-60"]').classes().includes('is-msg-target'))
      expect(scrollSpy).toHaveBeenCalledWith({ behavior: 'smooth', block: 'center' })

      // ?thread= takes precedence over #msg-: no message target flash.
      scrollSpy.mockClear()
      await wrapper.setProps({ route: leaderRouteWithHash('#msg-msg-70', 'msg-70') })
      await waitFor(() => wrapper.find('[data-testid="thread-panel"]').exists())
      expect(wrapper.find('[data-message-id="msg-70"]').classes()).not.toContain('is-msg-target')
      expect(scrollSpy).not.toHaveBeenCalled()
    } finally {
      wrapper.unmount()
      Element.prototype.scrollIntoView = original
    }
  })

  it('loads an around window for an unloaded target, with earlier/later paging from the window bounds', async () => {
    const all = rows(1, 100)
    const fetchMock = leaderPageFetch(all)
    vi.stubGlobal('fetch', fetchMock)
    const original = Element.prototype.scrollIntoView
    const scrollSpy = vi.fn()
    Element.prototype.scrollIntoView = scrollSpy
    const wrapper = mount(DesktopLeaderPage, {
      attachTo: document.body,
      props: { route: leaderRouteWithHash('#msg-msg-40'), onNavigate: vi.fn() },
    })
    try {
      await waitFor(() => wrapper.findAll('[data-message-id]').length === 51)
      await waitFor(() => wrapper.find('[data-message-id="msg-40"]').classes().includes('is-msg-target'))
      const urls = messageUrls(fetchMock)
      const around = urls.find((url) => url.searchParams.get('aroundMessageId') === 'msg-40')
      expect(around).toBeTruthy()
      expect(around!.searchParams.get('limit')).toBe('51')
      expect(scrollSpy).toHaveBeenCalledWith({ behavior: 'smooth', block: 'center' })
      expect(wrapper.find('[data-message-id="msg-100"]').exists()).toBe(false)
      expect(wrapper.find('[data-testid="load-earlier"]').exists()).toBe(true)
      expect(wrapper.find('[data-testid="load-later"]').exists()).toBe(true)

      await wrapper.get('[data-testid="load-later"]').trigger('click')
      await waitFor(() => wrapper.find('[data-message-id="msg-100"]').exists())
      expect(messageUrls(fetchMock).some((url) => url.searchParams.get('afterSeq') === '65')).toBe(true)
      await waitFor(() => !wrapper.find('[data-testid="load-later"]').exists())

      await wrapper.get('[data-testid="load-earlier"]').trigger('click')
      await waitFor(() => wrapper.find('[data-message-id="msg-1"]').exists())
      expect(messageUrls(fetchMock).some((url) => url.searchParams.get('beforeSeq') === '15')).toBe(true)
      await waitFor(() => !wrapper.find('[data-testid="load-earlier"]').exists())
    } finally {
      wrapper.unmount()
      Element.prototype.scrollIntoView = original
    }
  })

  it('executor deep-links an unloaded message via loadAround and reports anchor_missing for a missing one', async () => {
    resetDraftCacheForTests()
    resetOutboxCacheForTests()
    const all = rows(1, 100)
    const fetchMock = leaderPageFetch(all)
    vi.stubGlobal('fetch', fetchMock)
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/rooms', name: 'leaders', component: { template: '<div />' } },
        { path: '/rooms/:room', name: 'leader', component: { template: '<div />' } },
      ],
    })
    await router.push('/rooms/room-1')
    await router.isReady()
    const Host = defineComponent({
      setup() {
        const route = useRoute()
        const r = useRouter()
        const view = computed(() => viewRouteFromRouter(route))
        return () =>
          h(DesktopLeaderPage, {
            route: view.value,
            onNavigate: (path: string) => {
              void r.push(path)
            },
          })
      },
    })
    const wrapper = mount(Host, {
      global: { plugins: [router] },
      attachTo: document.body,
    })
    const results: Array<{ commandId: string; body: Record<string, unknown> }> = []
    const executor = createPageRouter({
      router,
      getViewId: () => 'view-room',
      hasUnsaved: () => false,
      reportResult: (commandId, body) => {
        results.push({ commandId, body: { ...body } })
      },
      settleTimeoutMs: 1200,
      anchorTimeoutMs: 120,
      intervalMs: 10,
      log: vi.fn(),
    })
    try {
      await waitFor(() => wrapper.find('[data-message-id="msg-100"]').exists(), 8000)
      executor.enqueue({ commandId: 'deep', action: 'push', to: '/rooms/room-1#msg-msg-40' })
      await executor.waitForIdle()
      expect(results[0]).toEqual({
        commandId: 'deep',
        body: { viewId: 'view-room', status: 'ok', url: '/rooms/room-1#msg-msg-40' },
      })
      expect(
        messageUrls(fetchMock).some((url) => url.searchParams.get('aroundMessageId') === 'msg-40'),
      ).toBe(true)
      await waitFor(() => wrapper.find('[data-message-id="msg-40"]').exists(), 1000)

      executor.enqueue({
        commandId: 'missing',
        action: 'push',
        to: '/rooms/room-1#msg-msg-missing',
      })
      await executor.waitForIdle()
      expect(results[1]).toEqual({
        commandId: 'missing',
        body: {
          viewId: 'view-room',
          status: 'anchor_missing',
          url: '/rooms/room-1#msg-msg-missing',
        },
      })
      await waitFor(() => wrapper.find('[data-testid="msg-target-hint"]').exists(), 1000)
    } finally {
      wrapper.unmount()
      clearPageSettled()
    }
  })

  it('reacts to window hashchange events and clears the target when the hash is removed', async () => {
    const original = window.location.pathname + window.location.search + window.location.hash
    const wrapper = mount(DesktopLeaderPage, {
      attachTo: document.body,
      props: { route: leaderRouteWithHash(), onNavigate: vi.fn() },
    })
    try {
      await waitFor(() => wrapper.find('[data-message-id="msg-100"]').exists())
      window.history.replaceState(null, '', `${window.location.pathname}${window.location.search}#msg-msg-75`)
      window.dispatchEvent(new HashChangeEvent('hashchange'))
      await waitFor(() => wrapper.find('[data-message-id="msg-75"]').classes().includes('is-msg-target'))

      window.history.replaceState(null, '', original)
      window.dispatchEvent(new HashChangeEvent('hashchange'))
      await waitFor(() => !wrapper.find('[data-message-id="msg-75"]').classes().includes('is-msg-target'))
      expect(wrapper.find('.is-msg-target').exists()).toBe(false)
    } finally {
      wrapper.unmount()
      window.history.replaceState(null, '', original)
    }
  })

  it('loads an off-window thread deep link around its root and focuses the linked reply', async () => {
    const all = rows(1, 100)
    all.push(row(101, { id: 'reply-old', threadRootId: 'msg-40', content: ['旧回复'] }))
    all.push(row(102, { id: 'reply-new', threadRootId: 'msg-40', content: ['新回复'] }))
    const fetchMock = leaderPageFetch(all)
    vi.stubGlobal('fetch', fetchMock)
    const original = Element.prototype.scrollIntoView
    const scrollSpy = vi.fn()
    Element.prototype.scrollIntoView = scrollSpy
    const wrapper = mount(DesktopLeaderPage, {
      attachTo: document.body,
      props: { route: leaderRouteWithHash(undefined, 'reply-old'), onNavigate: vi.fn() },
    })
    try {
      await waitFor(() => wrapper.find('[data-testid="thread-panel"]').exists(), 2000)
      expect(wrapper.find('[data-testid="thread-missing"]').exists()).toBe(false)
      expect(
        wrapper.get('[data-testid="thread-panel"] [data-testid="thread-root-text"]').text(),
      ).toContain('message 40')
      await waitFor(
        () =>
          wrapper
            .find('[data-testid="thread-reply"][data-reply-id="reply-old"]')
            .classes()
            .includes('is-thread-target'),
        2000,
      )
      expect(wrapper.find('[data-testid="thread-reply"][data-reply-id="reply-new"]').exists()).toBe(true)
      expect(scrollSpy).toHaveBeenCalledWith({ behavior: 'smooth', block: 'center' })
      const urls = messageUrls(fetchMock)
      expect(urls.some((url) => url.searchParams.get('threadRootId') === 'reply-old')).toBe(true)
      expect(urls.some((url) => url.searchParams.get('aroundMessageId') === 'msg-40')).toBe(true)
      // The reply sits after the newest room page and the root far before it:
      // the window is re-centred on the root instead of showing a missing hint.
      expect(wrapper.find('[data-message-id="msg-40"]').exists()).toBe(true)
      expect(wrapper.find('[data-message-id="msg-100"]').exists()).toBe(false)
    } finally {
      wrapper.unmount()
      Element.prototype.scrollIntoView = original
    }
  })

  it('shows a non-blocking hint for a missing target and returns to the newest window', async () => {
    const all = rows(1, 100)
    const fetchMock = leaderPageFetch(all)
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mount(DesktopLeaderPage, {
      attachTo: document.body,
      props: { route: leaderRouteWithHash('#msg-msg-missing'), onNavigate: vi.fn() },
    })
    try {
      await waitFor(() => wrapper.find('[data-testid="msg-target-hint"]').exists())
      expect(wrapper.get('[data-testid="msg-target-hint"]').text()).toContain('这条消息不存在或还没加载')
      expect(messageUrls(fetchMock).some((url) => url.searchParams.get('aroundMessageId') === 'msg-missing')).toBe(true)
      await waitFor(() => wrapper.find('[data-message-id="msg-100"]').exists())
      expect(wrapper.find('[data-testid="msg-target-hint"]').exists()).toBe(true)
      expect(wrapper.find('.is-msg-target').exists()).toBe(false)
    } finally {
      wrapper.unmount()
    }
  })
})

describe('Leader page reconnect catch-up', () => {
  it('uses loadAfter for events.resyncEpoch and merges arriving messages into the current window', async () => {
    resetDraftCacheForTests()
    resetOutboxCacheForTests()
    const all = rows(1, 100)
    const fetchMock = leaderPageFetch(all)
    vi.stubGlobal('fetch', fetchMock)
    const events = useEventsStore()
    const wrapper = mount(DesktopLeaderPage, {
      attachTo: document.body,
      props: { route: leaderRouteWithHash(), onNavigate: vi.fn() },
    })
    try {
      await waitFor(() => wrapper.find('[data-message-id="msg-100"]').exists())
      await flushPromises()
      const before = messageUrls(fetchMock).length
      expect(before).toBe(1)

      all.push(row(101, { content: ['message 101'] }))
      events.resyncEpoch += 1
      await waitFor(() => messageUrls(fetchMock).length > before)
      await waitFor(() => wrapper.find('[data-message-id="msg-101"]').exists())
      const after = messageUrls(fetchMock)[before]!
      expect(after.searchParams.get('afterSeq')).toBe('100')
      expect(after.searchParams.get('limit')).toBe('50')
      expect(after.searchParams.has('beforeSeq')).toBe(false)
      expect(after.searchParams.has('aroundSeq')).toBe(false)
      expect(wrapper.find('[data-message-id="msg-100"]').exists()).toBe(true)
      expect(wrapper.find('[data-message-id="msg-51"]').exists()).toBe(true)
    } finally {
      wrapper.unmount()
    }
  })
})

describe('Boss conversation (CoS Chat) unread divider', () => {
  function setupBoss(extra: Record<string, unknown> = {}, count = 20) {
    return mount(BossConversation, {
      props: { cos, messages: messages(count), onSend: vi.fn(), ...extra },
      attachTo: document.body,
    })
  }

  it('renders and scrolls to 新消息 above the first unread from this open response', async () => {
    const original = Element.prototype.scrollIntoView
    const scrollSpy = vi.fn()
    Element.prototype.scrollIntoView = scrollSpy
    const wrapper = setupBoss({ unreadFromSeq: 16 })
    try {
      await waitFor(() => wrapper.find('[data-testid="new-messages-divider"]').exists())
      await flushPromises()
      await nextTick()
      await flushPromises()
      const html = wrapper.html()
      expect(wrapper.get('[data-testid="new-messages-divider"]').text()).toBe('新消息')
      expect(html.indexOf('new-messages-divider')).toBeLessThan(html.indexOf('data-message-id="m-16"'))
      expect(html.indexOf('data-message-id="m-15"')).toBeLessThan(html.indexOf('new-messages-divider'))
      expect(scrollSpy).toHaveBeenCalledWith({ block: 'start' })
    } finally {
      wrapper.unmount()
      Element.prototype.scrollIntoView = original
    }
  })

  it('shows no divider when unreadFromSeq is absent', async () => {
    const original = Element.prototype.scrollIntoView
    const scrollSpy = vi.fn()
    Element.prototype.scrollIntoView = scrollSpy
    const wrapper = setupBoss({})
    try {
      await new Promise((r) => setTimeout(r, 20))
      await flushPromises()
      expect(wrapper.find('[data-testid="new-messages-divider"]').exists()).toBe(false)
      expect(scrollSpy).not.toHaveBeenCalled()
    } finally {
      wrapper.unmount()
      Element.prototype.scrollIntoView = original
    }
  })
})

describe('CoS Chat unread outside first window and reconnect resync', () => {
  it('loads an around window at unreadFromSeq when the unread marker predates the newest page', async () => {
    const all = rows(1, 100).map((item) => ({
      ...item,
      author: 'cos',
      authorKind: 'cos',
    }))
    const fetchMock = vi.fn(async (input: string) => {
      const url = new URL(String(input), 'http://localhost')
      if (url.pathname === '/api/v1/rooms/boss-room/messages') {
        return messagePage(all, url.searchParams, 10)
      }
      if (url.pathname === '/api/v1/rooms/boss-room') {
        return ok({ id: 'boss-room', kind: 'boss', status: 'open', latestSeq: 100, members: ['boss', 'cos'] })
      }
      if (url.pathname === '/api/v1/cos') {
        return ok({
          agent: { id: 'cos', name: 'CoS', role: 'cos', runtime: 'dsh', status: 'idle' },
          roomId: 'boss-room',
          currentRoomId: 'boss-room',
        })
      }
      if (url.pathname === '/api/v1/agents') return ok({ agents: [] })
      return ok({})
    })
    vi.stubGlobal('fetch', fetchMock)
    const scope = effectScope()
    try {
      const boss = scope.run(() => useBossRoom())!
      await boss.load()
      await flushPromises()
      const urls = messageUrls(fetchMock)
      expect(urls[0]!.searchParams.has('aroundSeq')).toBe(false)
      const around = urls.find((url) => url.searchParams.get('aroundSeq') === '10')
      expect(around).toBeTruthy()
      expect(around!.searchParams.get('limit')).toBe('51')
      expect(boss.unreadFromSeq.value).toBe(10)
      expect(boss.messages.value.some((message) => message.id === 'msg-10')).toBe(true)
      expect(boss.hasLaterMessages.value).toBe(true)
    } finally {
      scope.stop()
    }
  })

  it('appends after the loaded max on events.resyncEpoch instead of reloading the first page', async () => {
    const all = rows(1, 100).map((item) => ({
      ...item,
      author: 'cos',
      authorKind: 'cos',
    }))
    const fetchMock = vi.fn(async (input: string) => {
      const url = new URL(String(input), 'http://localhost')
      if (url.pathname === '/api/v1/rooms/boss-room/messages') return messagePage(all, url.searchParams)
      if (url.pathname === '/api/v1/rooms/boss-room') {
        return ok({ id: 'boss-room', kind: 'boss', status: 'open', latestSeq: 100, members: ['boss', 'cos'] })
      }
      if (url.pathname === '/api/v1/cos') {
        return ok({
          agent: { id: 'cos', name: 'CoS', role: 'cos', runtime: 'dsh', status: 'idle' },
          roomId: 'boss-room',
          currentRoomId: 'boss-room',
        })
      }
      if (url.pathname === '/api/v1/agents') return ok({ agents: [] })
      return ok({})
    })
    vi.stubGlobal('fetch', fetchMock)
    const events = useEventsStore()
    const scope = effectScope()
    try {
      const boss = scope.run(() => useBossRoom())!
      await boss.load()
      await flushPromises()
      expect(boss.messages.value.map((m) => m.seq)).toEqual(rows(51, 100).map((r) => r.seq))
      const before = messageUrls(fetchMock).length

      events.resyncEpoch += 1
      await nextTick()
      await waitFor(() => messageUrls(fetchMock).length > before)
      await flushPromises()
      const after = messageUrls(fetchMock)[before]!
      expect(after.searchParams.get('afterSeq')).toBe('100')
      expect(after.searchParams.get('limit')).toBe('50')
      expect(after.searchParams.has('beforeSeq')).toBe(false)
      expect(after.searchParams.has('aroundSeq')).toBe(false)
      expect(boss.messages.value.every((m, i, list) => i === 0 || m.seq > list[i - 1]!.seq)).toBe(true)
    } finally {
      scope.stop()
    }
  })
})
