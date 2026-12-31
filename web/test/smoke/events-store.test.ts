import { describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAgentsStore } from '../../src/stores/agents'
import { useEventsStore } from '../../src/stores/events'
import { useProjectsStore } from '../../src/stores/projects'
import { useRoomsStore } from '../../src/stores/rooms'
import { useCoSStore } from '../../src/stores/cos'
import { useSitesStore } from '../../src/stores/sites'
import { useWorkingStore } from '../../src/stores/working'
import { useViewContextStore } from '../../src/stores/viewContext'
import { useUiStore } from '../../src/stores/ui'
import { useDeliveryFailuresStore } from '../../src/stores/deliveryFailures'
import { normalizeCoSInfo } from '../../src/api/cos'

/**
 * Events store on the real Pinia stores: a hand-built SSE stream goes through
 * SseConnection into handleEvent, and we assert what lands in the rooms
 * projection plus the reconnect/resync side effects. Only the global
 * projection loaders are spied (they are REST calls unrelated to SSE).
 */

const encoder = new TextEncoder()

function pendingResponse() {
  let controller!: ReadableStreamDefaultController<Uint8Array>
  const stream = new ReadableStream<Uint8Array>({
    start(c) {
      controller = c
    },
  })
  return {
    response: { ok: true, status: 200, body: stream } as unknown as Response,
    push: (chunk: string) => controller.enqueue(encoder.encode(chunk)),
    close: () => controller.close(),
  }
}

function frame(id: string, type: string, data: Record<string, unknown>): string {
  return `id: ${id}\nevent: ${type}\ndata: ${JSON.stringify({ type, data })}\n\n`
}

async function flush(times = 25): Promise<void> {
  for (let i = 0; i < times; i += 1) await Promise.resolve()
}

function stubGlobalLoaders() {
  vi.spyOn(useAgentsStore(), 'load').mockResolvedValue([])
  vi.spyOn(useSitesStore(), 'load').mockResolvedValue([])
  vi.spyOn(useCoSStore(), 'load').mockResolvedValue(null)
  vi.spyOn(useRoomsStore(), 'loadAllRooms').mockResolvedValue([])
  vi.spyOn(useProjectsStore(), 'loadProjects').mockResolvedValue([])
}

describe('events store SSE handling', () => {
  it('applies message.created and message.updated to the rooms projection', async () => {
    stubGlobalLoaders()
    const stream = pendingResponse()
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(stream.response)))
    const events = useEventsStore()
    const rooms = useRoomsStore()
    const agents = useAgentsStore()
    events.start()
    await flush()

    stream.push(
      frame('1', 'message.created', {
        roomId: 'room-1',
        message: { id: 'm1', seq: 1, author: 'leader-a', authorKind: 'leader', kind: 'text', content: ['hello'] },
      }),
    )
    await flush()
    expect(rooms.messagesOf('room-1')).toHaveLength(1)
    expect(rooms.messagesOf('room-1')[0]).toMatchObject({ id: 'm1', content: ['hello'] })
    expect(rooms.unreadOf('room-1')).toBe(1)
    expect(agents.load).toHaveBeenCalled()

    stream.push(
      frame('2', 'message.updated', {
        roomId: 'room-1',
        message: { id: 'm1', seq: 1, author: 'leader-a', authorKind: 'leader', kind: 'text', content: ['edited'] },
      }),
    )
    await flush()
    expect(rooms.messagesOf('room-1')).toHaveLength(1)
    expect(rooms.messagesOf('room-1')[0].content).toEqual(['edited'])
    // An update is not a new message: the unread counter must not move.
    expect(rooms.unreadOf('room-1')).toBe(1)

    events.stop()
  })

  it('signals dashboard activity for agent state and request/decision cards only', async () => {
    stubGlobalLoaders()
    const stream = pendingResponse()
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(stream.response)))
    const events = useEventsStore()
    events.start()
    await flush()
    const agentsBefore = events.dashboardAgentsSeq
    const approvalsBefore = events.dashboardApprovalsSeq

    stream.push(frame('1', 'agent.status', { agentId: 'agent-x', status: 'idle' }))
    await flush()
    expect(events.dashboardAgentsSeq).toBe(agentsBefore + 1)

    stream.push(frame('2', 'agent.working', { agentId: 'agent-x', working: true }))
    await flush()
    expect(events.dashboardAgentsSeq).toBe(agentsBefore + 2)
    expect(events.dashboardApprovalsSeq).toBe(approvalsBefore)

    // Plain text does not touch the approval list.
    stream.push(
      frame('3', 'message.created', {
        roomId: 'room-d',
        message: { id: 'plain-1', seq: 1, author: 'l', authorKind: 'leader', kind: 'text', content: ['hi'] },
      }),
    )
    await flush()
    expect(events.dashboardApprovalsSeq).toBe(approvalsBefore)

    stream.push(
      frame('4', 'message.created', {
        roomId: 'room-d',
        message: {
          id: 'req-1', seq: 2, author: 'l', authorKind: 'leader', kind: 'text',
          content: [{ type: 'request', kind: 'handback', taskId: 't1', body: 'done' }],
        },
      }),
    )
    await flush()
    expect(events.dashboardApprovalsSeq).toBe(approvalsBefore + 1)

    stream.push(
      frame('5', 'message.updated', {
        roomId: 'room-d',
        message: {
          id: 'dec-1', seq: 3, author: 'boss', authorKind: 'boss', kind: 'text',
          content: [{ type: 'decision', request: 'req-1', approve: true }],
        },
      }),
    )
    await flush()
    expect(events.dashboardApprovalsSeq).toBe(approvalsBefore + 2)
    expect(events.dashboardAgentsSeq).toBe(agentsBefore + 2)

    events.stop()
  })

  it('does not raise unread when message.updated arrives for a room never loaded', async () => {
    stubGlobalLoaders()
    const stream = pendingResponse()
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(stream.response)))
    const events = useEventsStore()
    const rooms = useRoomsStore()
    // An open leader room the boss has read; a message is not loaded locally.
    // A later update publishes message.updated from the leader's author row.
    rooms.upsertRoom({ id: 'room-update', kind: 'leader', status: 'open', latestSeq: 1, members: [], unreadCount: 0 })
    expect(rooms.unreadOf('room-update')).toBe(0)
    events.start()
    await flush()

    stream.push(
      frame('1', 'message.updated', {
        roomId: 'room-update',
        message: { id: 'm-update', seq: 1, author: 'leader-a', authorKind: 'leader', kind: 'text', content: ['edited'] },
      }),
    )
    await flush()

    expect(rooms.messagesOf('room-update')).toHaveLength(1)
    expect(rooms.messagesOf('room-update')[0]).toMatchObject({ id: 'm-update', content: ['edited'] })
    expect(rooms.unreadOf('room-update')).toBe(0)
    events.stop()
  })

  it('ignores events without a room/message and unknown event types', async () => {
    stubGlobalLoaders()
    const stream = pendingResponse()
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(stream.response)))
    const events = useEventsStore()
    const rooms = useRoomsStore()
    events.start()
    await flush()

    stream.push(frame('1', 'message.created', {}))
    stream.push(frame('2', 'message.created', { roomId: 'room-1' }))
    stream.push(frame('3', 'something.else', { roomId: 'room-1' }))
    await flush()

    expect(rooms.messagesOf('room-1')).toHaveLength(0)
    expect(events.lastEventId).toBe('3')
    events.stop()
  })

  it('resumes after a disconnect, bumps resyncEpoch and reloads the projections', async () => {
    vi.useFakeTimers()
    vi.spyOn(Math, 'random').mockReturnValue(0)
    stubGlobalLoaders()
    const first = pendingResponse()
    const second = pendingResponse()
    const fetchMock = vi.fn().mockResolvedValueOnce(first.response).mockResolvedValueOnce(second.response)
    vi.stubGlobal('fetch', fetchMock)
    const events = useEventsStore()
    const rooms = useRoomsStore()
    const agents = useAgentsStore()
    events.start()
    await flush()

    first.push(
      frame('7', 'message.created', {
        roomId: 'room-1',
        message: { id: 'm1', seq: 7, author: 'leader-a', authorKind: 'leader', kind: 'text', content: ['before drop'] },
      }),
    )
    await flush()
    first.close()
    await flush()

    expect(events.status).toBe('reconnecting')
    expect(events.lastError).not.toBe('')
    const epochBefore = events.resyncEpoch
    const loadsBefore = agents.load.mock.calls.length

    vi.advanceTimersByTime(500)
    await flush()

    expect(fetchMock).toHaveBeenCalledTimes(2)
    const [url, init] = fetchMock.mock.calls[1] as [string, RequestInit]
    expect(url).toContain('after=7')
    expect(init.headers).toMatchObject({ 'Last-Event-ID': '7' })
    expect(events.status).toBe('live')
    expect(events.resyncEpoch).toBe(epochBefore + 1)
    expect(agents.load.mock.calls.length).toBeGreaterThan(loadsBefore)
    expect(rooms.loadAllRooms).toHaveBeenCalledWith(true)
    expect(useProjectsStore().loadProjects).toHaveBeenCalledWith(true)
    expect(rooms.messagesOf('room-1')).toHaveLength(1)

    events.stop()
  })

  it('clears working pills when a reconnect resync finishes after the stream dropped again', async () => {
    vi.useFakeTimers()
    vi.spyOn(Math, 'random').mockReturnValue(0)
    stubGlobalLoaders()
    const first = pendingResponse()
    const second = pendingResponse()
    const fetchMock = vi.fn().mockResolvedValueOnce(first.response).mockResolvedValueOnce(second.response)
    vi.stubGlobal('fetch', fetchMock)
    const events = useEventsStore()
    const agents = useAgentsStore()
    const working = useWorkingStore()
    const resyncGate: { release?: () => void } = {}
    let requestedAt = 0
    vi.mocked(agents.load).mockImplementation(async () => {
      requestedAt = Date.now()
      await new Promise<void>((resolve) => {
        resyncGate.release = resolve
      })
      // Mimic the real load: apply a snapshot that still reports the turn.
      working.reconcileAgents(
        [{ id: 'leader-1', name: 'Leader', role: 'leader', status: 'running', currentRoomId: 'room-1', working: true }],
        requestedAt,
      )
      return []
    })
    events.start()
    await flush()

    first.push(
      frame('1', 'agent.working', {
        agentId: 'leader-1',
        agentName: 'Leader',
        role: 'leader',
        roomId: 'room-1',
        working: true,
      }),
    )
    await flush()
    expect(working.agentsInRoom('room-1')).toHaveLength(1)

    first.close()
    await flush()
    expect(events.status).toBe('reconnecting')
    expect(working.agentsInRoom('room-1')).toHaveLength(0)

    vi.advanceTimersByTime(500)
    await flush()
    expect(events.status).toBe('live')
    expect(agents.load).toHaveBeenCalled()

    // The stream drops while the resync's GET /agents is still in flight;
    // its late working=true snapshot must not resurrect the pill.
    second.close()
    await flush()
    expect(events.status).toBe('reconnecting')
    resyncGate.release?.()
    await flush(40)
    expect(working.agentsInRoom('room-1')).toHaveLength(0)

    events.stop()
  })

  it('aborts the open stream while offline and resumes from its cursor', async () => {
    stubGlobalLoaders()
    const first = pendingResponse()
    const next = pendingResponse()
    const fetcher = vi.fn().mockResolvedValueOnce(first.response).mockResolvedValueOnce(next.response)
    vi.stubGlobal('fetch', fetcher)
    const events = useEventsStore()
    events.start()
    await flush()
    first.push(frame('17', 'test', {}))
    await flush()
    window.dispatchEvent(new Event('offline'))
    expect(fetcher.mock.calls[0][1].signal.aborted).toBe(true)
    first.close()
    await flush()
    expect(events.status).toBe('offline')
    window.dispatchEvent(new Event('online'))
    await flush()
    expect(fetcher.mock.calls[1][1].headers['Last-Event-ID']).toBe('17')
    expect(events.status).toBe('live')
    expect(events.resyncEpoch).toBe(1)
    events.stop()
  })

  it('marks the stream unauthorized on 401 without retrying', async () => {
    vi.useFakeTimers()
    const fetchMock = vi.fn(() => Promise.resolve({ ok: false, status: 401, body: null } as unknown as Response))
    vi.stubGlobal('fetch', fetchMock)
    const events = useEventsStore()
    events.start()
    await flush()

    expect(events.status).toBe('unauthorized')
    expect(events.lastError).toContain('鉴权')
    vi.advanceTimersByTime(60_000)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    events.stop()
  })

  it('restart() rebuilds the stream after an auth failure and recovers to live', async () => {
    vi.useFakeTimers()
    stubGlobalLoaders()
    const stream = pendingResponse()
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce({ ok: false, status: 401, body: null } as unknown as Response)
      .mockResolvedValueOnce(stream.response)
    vi.stubGlobal('fetch', fetchMock)
    const events = useEventsStore()
    events.start()
    await flush()
    expect(events.status).toBe('unauthorized')

    events.restart()
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(events.status).toBe('live')
    expect(events.lastError).toBe('')
    events.stop()
  })
})


describe('events store delivery.failed routing', () => {
  function seedCos(agentId = 'cos-1'): void {
    const cos = useCoSStore()
    cos.info = normalizeCoSInfo({
      agent: { id: agentId, name: 'CoS', role: 'cos', runtime: 'opencode', status: 'error', statusRaw: 'error' },
      roomId: 'room-boss',
      currentRoomId: 'room-boss',
      config: {},
      prompt: '',
      skills: [],
    })
    cos.loaded = true
  }

  it('toasts the CoS target and records every failed target (CoS included)', async () => {
    stubGlobalLoaders()
    seedCos('cos-1')
    const agents = useAgentsStore()
    agents.upsert({
      id: 'leader-1',
      name: 'Leader One',
      role: 'leader',
      runtime: 'opencode',
      status: 'error',
      statusRaw: 'error',
    })
    const stream = pendingResponse()
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(stream.response)))
    const events = useEventsStore()
    const ui = useUiStore()
    const deliveryFailures = useDeliveryFailuresStore()
    events.start()
    await flush()

    stream.push(
      frame('1', 'delivery.failed', {
        agentId: 'cos-1',
        roomId: 'room-boss',
        messages: 1,
        error: 'agent is error: provider down',
      }),
    )
    stream.push(
      frame('2', 'delivery.failed', {
        agentId: 'leader-1',
        roomId: 'room-1',
        messages: 1,
        error: 'agent is error: model unavailable',
      }),
    )
    await flush()

    expect(ui.toasts).toHaveLength(1)
    expect(ui.toasts[0]).toMatchObject({
      message: '投递失败：agent is error: provider down',
      tone: 'error',
    })
    expect(deliveryFailures.failureOf('cos-1')).toMatchObject({
      agentId: 'cos-1',
      roomId: 'room-boss',
      error: 'agent is error: provider down',
    })
    expect(deliveryFailures.failureOf('leader-1')).toMatchObject({
      agentId: 'leader-1',
      agentName: 'Leader One',
      roomId: 'room-1',
      error: 'agent is error: model unavailable',
    })
    expect(typeof deliveryFailures.failureOf('leader-1')?.at).toBe('string')
    expect(deliveryFailures.failuresInRoom('room-1')).toHaveLength(1)
    expect(deliveryFailures.failuresInRoom('room-boss')).toHaveLength(1)
    events.stop()
  })

  it('keeps the CoS toast when the payload carries role=cos before cos.id is loaded', async () => {
    stubGlobalLoaders()
    const stream = pendingResponse()
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(stream.response)))
    const events = useEventsStore()
    const ui = useUiStore()
    const deliveryFailures = useDeliveryFailuresStore()
    events.start()
    await flush()

    stream.push(
      frame('1', 'delivery.failed', {
        agentId: 'unloaded-cos',
        roomId: 'room-boss',
        role: 'cos',
        error: 'agent is stopped',
      }),
    )
    await flush()

    expect(ui.toasts).toHaveLength(1)
    expect(ui.toasts[0]).toMatchObject({ message: '投递失败：agent is stopped', tone: 'error' })
    expect(deliveryFailures.failureOf('unloaded-cos')).toMatchObject({
      agentId: 'unloaded-cos',
      agentName: 'unloaded-cos',
      role: 'cos',
      error: 'agent is stopped',
    })
    events.stop()
  })

  it('keeps system.notice info toasts unchanged', async () => {
    stubGlobalLoaders()
    const stream = pendingResponse()
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(stream.response)))
    const events = useEventsStore()
    const ui = useUiStore()
    events.start()
    await flush()

    stream.push(frame('1', 'system.notice', { message: '系统维护通知' }))
    await flush()

    expect(ui.toasts).toHaveLength(1)
    expect(ui.toasts[0]).toMatchObject({ message: '系统维护通知', tone: 'info' })
    events.stop()
  })

  it('clears a recorded failure on a non-error agent.status or agent.working=true, not on error', async () => {
    stubGlobalLoaders()
    const stream = pendingResponse()
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(stream.response)))
    const events = useEventsStore()
    const deliveryFailures = useDeliveryFailuresStore()
    const failure = { agentId: 'niuma-1', roomId: 'room-1', messages: 1, error: 'agent is error: boom' }
    events.start()
    await flush()

    stream.push(frame('1', 'delivery.failed', failure))
    await flush()
    expect(deliveryFailures.failureOf('niuma-1')).toBeDefined()

    // Still failing: an error status must not hide the failure line.
    stream.push(frame('2', 'agent.status', { agentId: 'niuma-1', status: 'error' }))
    await flush()
    expect(deliveryFailures.failureOf('niuma-1')).toBeDefined()

    // Non-error status clears the stale failure.
    stream.push(frame('3', 'agent.status', { agentId: 'niuma-1', status: 'idle' }))
    await flush()
    expect(deliveryFailures.failureOf('niuma-1')).toBeUndefined()

    stream.push(frame('4', 'delivery.failed', failure))
    await flush()
    expect(deliveryFailures.failureOf('niuma-1')).toBeDefined()

    // Working again clears it too.
    stream.push(frame('5', 'agent.working', { agentId: 'niuma-1', roomId: 'room-1', working: true }))
    await flush()
    expect(deliveryFailures.failureOf('niuma-1')).toBeUndefined()
    events.stop()
  })

  it('clears recorded failures on reset()', async () => {
    stubGlobalLoaders()
    const stream = pendingResponse()
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(stream.response)))
    const events = useEventsStore()
    const deliveryFailures = useDeliveryFailuresStore()
    events.start()
    await flush()

    stream.push(frame('1', 'delivery.failed', { agentId: 'niuma-1', roomId: 'room-1', error: 'boom' }))
    await flush()
    expect(deliveryFailures.failureOf('niuma-1')).toBeDefined()

    events.reset()
    expect(deliveryFailures.byAgent).toEqual({})
  })

  it('records the T1 failure fields (messageIds/agentStatus/hint) and survives a reload', async () => {
    stubGlobalLoaders()
    const stream = pendingResponse()
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(stream.response)))
    const events = useEventsStore()
    const deliveryFailures = useDeliveryFailuresStore()
    events.start()
    await flush()

    stream.push(
      frame('1', 'delivery.failed', {
        deliveryId: 'dlv-1',
        agentId: 'niuma-1',
        agentName: '阿牛',
        agentStatus: 'error',
        role: 'niuma',
        roomId: 'room-1',
        threadRootId: 'root-1',
        messageId: 'm-1',
        messageIds: ['m-1', 'm-2'],
        error: 'agent is error: boom',
        reason: 'agent is error: boom',
        failureClass: 'abandoned',
        hint: 'hint text',
      }),
    )
    await flush()

    expect(deliveryFailures.failureOf('niuma-1')).toMatchObject({
      deliveryId: 'dlv-1',
      agentStatus: 'error',
      threadRootId: 'root-1',
      messageIds: ['m-1', 'm-2'],
      failureClass: 'abandoned',
      hint: 'hint text',
      error: 'agent is error: boom',
    })
    expect(deliveryFailures.failuresForMessage('m-1')).toHaveLength(1)
    expect(deliveryFailures.failuresForMessage('m-2')).toHaveLength(1)

    // Simulate a page reload: a fresh pinia rehydrates the failures from
    // localStorage so the Boss/human still sees the hint.
    setActivePinia(createPinia())
    const reloaded = useDeliveryFailuresStore()
    expect(reloaded.failureOf('niuma-1')).toMatchObject({
      agentId: 'niuma-1',
      agentStatus: 'error',
      messageIds: ['m-1', 'm-2'],
    })
    expect(reloaded.failuresForMessage('m-1')).toHaveLength(1)
    events.stop()
  })

  it('records a CoS delivery failure while keeping its toast, and survives a reload', async () => {
    stubGlobalLoaders()
    seedCos('cos-1')
    const stream = pendingResponse()
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(stream.response)))
    const events = useEventsStore()
    const ui = useUiStore()
    const deliveryFailures = useDeliveryFailuresStore()
    events.start()
    await flush()

    stream.push(
      frame('1', 'delivery.failed', {
        deliveryId: 'dlv-cos-1',
        agentId: 'cos-1',
        agentName: 'CoS',
        agentStatus: 'error',
        role: 'cos',
        roomId: 'room-boss',
        messageId: 'm-1',
        messageIds: ['m-1'],
        error: 'agent is error: provider down',
        reason: 'agent is error: provider down',
        failureClass: 'abandoned',
        hint: 'hint text',
      }),
    )
    await flush()

    // CoS keeps its global toast, and the failure is recorded so the message
    // bubble can mark it undelivered (Boss -> CoS is the common case).
    expect(ui.toasts).toHaveLength(1)
    expect(ui.toasts[0]).toMatchObject({
      message: '投递失败：agent is error: provider down',
      tone: 'error',
    })
    expect(deliveryFailures.failureOf('cos-1')).toMatchObject({
      deliveryId: 'dlv-cos-1',
      agentId: 'cos-1',
      agentName: 'CoS',
      role: 'cos',
      agentStatus: 'error',
      roomId: 'room-boss',
      messageIds: ['m-1'],
      error: 'agent is error: provider down',
      hint: 'hint text',
    })
    expect(deliveryFailures.failuresForMessage('m-1')).toHaveLength(1)

    // Simulate a page refresh: a fresh pinia rehydrates the CoS failure from
    // localStorage so the bubble hint is still there.
    setActivePinia(createPinia())
    const reloaded = useDeliveryFailuresStore()
    expect(reloaded.failuresForMessage('m-1')).toHaveLength(1)
    expect(reloaded.failureOf('cos-1')).toMatchObject({
      agentId: 'cos-1',
      agentStatus: 'error',
      messageIds: ['m-1'],
    })
    events.stop()
  })
})

describe('events store ui.navigate + viewId', () => {
  it('connects with the memory viewId and sends id-less ui.navigate to page_router without touching cursor/global state', async () => {
    stubGlobalLoaders()
    const stream = pendingResponse()
    const resultPosts: Array<{ url: string; body: Record<string, unknown> }> = []
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url.includes('/api/v1/events')) return stream.response
      if (url.includes('/ui/commands/')) {
        resultPosts.push({
          url,
          body: JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>,
        })
        return {
          ok: true,
          status: 200,
          text: async () => JSON.stringify({ ok: true, data: { accepted: true } }),
        } as unknown as Response
      }
      return {
        ok: true,
        status: 200,
        text: async () => JSON.stringify({ ok: true, data: {} }),
      } as unknown as Response
    })
    vi.stubGlobal('fetch', fetchMock)
    const events = useEventsStore()
    const rooms = useRoomsStore()
    const viewContext = useViewContextStore()
    events.start()
    await flush()

    const firstUrl = new URL(String(fetchMock.mock.calls[0]![0]), 'http://localhost')
    expect(firstUrl.pathname).toBe('/api/v1/events')
    expect(firstUrl.searchParams.get('viewId')).toBe(viewContext.viewId)

    stream.push(frame('5', 'something.else', {}))
    await flush()
    expect(events.lastEventId).toBe('5')

    // Id-less directed command: must not advance Last-Event-ID or touch room state.
    stream.push(
      'event: message\ndata: {"type":"ui.navigate","data":{"commandId":"cmd-1","action":"current","to":""}}\n\n',
    )
    await flush(40)
    await vi.waitFor(() => expect(resultPosts).toHaveLength(1))
    expect(events.lastEventId).toBe('5')
    expect(rooms.messagesOf('room-1')).toHaveLength(0)
    expect(resultPosts[0]!.url).toContain('/api/v1/ui/commands/cmd-1/result')
    expect(resultPosts[0]!.body).toMatchObject({
      viewId: viewContext.viewId,
      status: 'ok',
    })
    expect(typeof resultPosts[0]!.body.url).toBe('string')
    events.stop()
  })
})
