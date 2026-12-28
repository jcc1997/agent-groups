import { describe, expect, it, vi } from 'vitest'
import { clearAuthToken, setAuthToken } from '../../src/api/auth'
import { onUnauthorized } from '../../src/api/client'
import { SseConnection, type SseState } from '../../src/api/sse'
import type { SseEvent } from '../../src/api/types'

/**
 * SseConnection is the browser side of the Hub event stream (fetch +
 * ReadableStream, because EventSource cannot send the bearer token). These
 * tests drive it with hand-built streams: frame parsing, resume headers,
 * backoff, stop and terminal auth failures are all deterministic here.
 */

const encoder = new TextEncoder()

function responseFrom(chunks: string[]): Response {
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const chunk of chunks) controller.enqueue(encoder.encode(chunk))
      controller.close()
    },
  })
  return { ok: true, status: 200, body: stream } as unknown as Response
}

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

function httpResponse(status: number): Response {
  return { ok: status >= 200 && status < 300, status, body: null } as unknown as Response
}

/** Resolve chained promise continuations without touching timers. */
async function flush(times = 25): Promise<void> {
  for (let i = 0; i < times; i += 1) await Promise.resolve()
}

function connect(viewId?: string): {
  conn: SseConnection
  events: SseEvent[]
  states: Array<[SseState, number]>
} {
  const events: SseEvent[] = []
  const states: Array<[SseState, number]> = []
  const conn = new SseConnection({
    ...(viewId ? { viewId } : {}),
    onEvent: (event) => events.push(event),
    onState: (state, attempt) => states.push([state, attempt]),
  })
  conn.start()
  return { conn, events, states }
}

// The frame parser is private by design; these tests drive it directly through
// its consume() entry point (no fetch, no timers).
interface ConsumeCapable {
  consume(chunk: string): void
}

function feed(conn: SseConnection, chunk: string): void {
  ;(conn as unknown as ConsumeCapable).consume(chunk)
}

function newConnection() {
  const onEvent = vi.fn()
  const onState = vi.fn()
  const conn = new SseConnection({ onEvent, onState })
  return { conn, onEvent, onState }
}

describe('SseConnection', () => {
  it('parses id/event/data frames, unwraps nested data and ignores heartbeats', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(() =>
        Promise.resolve(
          responseFrom([
            ': ping\n\n',
            'id: evt-1\nevent: message.created\ndata: {"type":"message.created","ts":"2026-12-20T00:00:00Z","data":{"roomId":"r1","message":{"id":"m1","seq":1}}}\n\n',
            'id: evt-2\ndata: {"type":"message.updated","data":{"roomId":"r1","message":{"id":"m1","seq":1,"content":["edited"]}}}\n\n',
            'id: evt-3\ndata: not-json\n\n',
          ]),
        ),
      ),
    )
    const { conn, events } = connect()

    await vi.waitFor(() => expect(events).toHaveLength(2))
    expect(events[0]).toMatchObject({
      id: 'evt-1',
      type: 'message.created',
      ts: '2026-12-20T00:00:00Z',
      data: { roomId: 'r1', message: { id: 'm1', seq: 1 } },
    })
    // `data` is unwrapped once: the store handlers expect the payload itself.
    expect(events[1]).toEqual({
      id: 'evt-2',
      type: 'message.updated',
      ts: undefined,
      data: { roomId: 'r1', message: { id: 'm1', seq: 1, content: ['edited'] } },
    })
    // Malformed JSON is dropped, not delivered as an empty event.
    expect(events.map((event) => event.id)).toEqual(['evt-1', 'evt-2'])
    conn.stop()
  })

  it('reassembles frames split across chunks and joins multi-line data', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(() =>
        Promise.resolve(
          responseFrom([
            'id: 1\ndata: {"type":"a",',
            ' "data":{"k":1}}\n\n',
            'data: {"type":"b",\ndata: "data":{"k":2}}\n\n',
          ]),
        ),
      ),
    )
    const { conn, events } = connect()

    await vi.waitFor(() => expect(events).toHaveLength(2))
    expect(events[0]).toMatchObject({ id: '1', type: 'a', data: { k: 1 } })
    expect(events[1]).toMatchObject({ type: 'b', data: { k: 2 } })
    conn.stop()
  })

  it('resumes with Last-Event-ID and ?after=, and sends the bearer token only in Authorization', async () => {
    vi.useFakeTimers()
    vi.spyOn(Math, 'random').mockReturnValue(0)
    setAuthToken('tok-1')
    const first = pendingResponse()
    const second = pendingResponse()
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(first.response)
      .mockResolvedValueOnce(second.response)
    vi.stubGlobal('fetch', fetchMock)
    const { conn } = connect()
    await flush()

    first.push('id: 42\nevent: message.created\ndata: {"type":"message.created","data":{"x":1}}\n\n')
    await flush()
    first.close()
    await flush()

    vi.advanceTimersByTime(500)
    await flush()

    expect(fetchMock).toHaveBeenCalledTimes(2)
    const [url, init] = fetchMock.mock.calls[1] as [string, RequestInit]
    expect(url).toContain('after=42')
    // SEC-2: the long-lived boss token never goes into the URL query string.
    expect(new URL(url, 'http://localhost').searchParams.has('token')).toBe(false)
    expect(url).not.toContain('token=')
    expect(init.headers).toMatchObject({
      'Last-Event-ID': '42',
      Authorization: 'Bearer tok-1',
    })
    const [firstUrl, firstInit] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(new URL(firstUrl, 'http://localhost').searchParams.has('token')).toBe(false)
    expect(firstInit.headers).toMatchObject({ Authorization: 'Bearer tok-1' })
    conn.stop()
    clearAuthToken()
  })

  it('backs off exponentially and stops reconnecting after stop()', async () => {
    vi.useFakeTimers()
    vi.spyOn(Math, 'random').mockReturnValue(0)
    // A failing connection (no successful response) keeps raising the attempt,
    // which is what the exponential backoff is for. A stream that opens and
    // then ends resets the attempt to 0 by design.
    const fetchMock = vi.fn(() => Promise.reject(new Error('network down')))
    vi.stubGlobal('fetch', fetchMock)
    const { conn, states } = connect()
    await flush()

    expect(states.at(-1)).toEqual(['reconnecting', 1])
    vi.advanceTimersByTime(499)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    vi.advanceTimersByTime(1)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(2)

    // Second failure schedules attempt 2, so the next wait is 1000ms.
    vi.advanceTimersByTime(999)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    vi.advanceTimersByTime(1)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(3)

    conn.stop()
    expect(states.at(-1)).toEqual(['idle', 0])
    vi.advanceTimersByTime(60_000)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(3)
  })

  it('honours a server retry: hint for the next backoff', async () => {
    vi.useFakeTimers()
    vi.spyOn(Math, 'random').mockReturnValue(0)
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(responseFrom(['retry: 1000\n\n']))
      .mockResolvedValue(responseFrom([]))
    vi.stubGlobal('fetch', fetchMock)
    const { conn } = connect()
    await flush()

    vi.advanceTimersByTime(999)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    vi.advanceTimersByTime(1)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    conn.stop()
  })

  it('goes to unauthorized on 401 instead of reconnecting, and notifies the auth listener', async () => {
    vi.useFakeTimers()
    const listener = vi.fn()
    const off = onUnauthorized(listener)
    const fetchMock = vi.fn(() => Promise.resolve(httpResponse(401)))
    vi.stubGlobal('fetch', fetchMock)
    const { conn, states } = connect()
    await flush()

    expect(states.at(-1)).toEqual(['unauthorized', 0])
    expect(listener).toHaveBeenCalledTimes(1)
    vi.advanceTimersByTime(60_000)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    conn.stop()
    off()
  })

  it('goes to unauthorized on 403 without reconnecting and without clearing the token', async () => {
    vi.useFakeTimers()
    const listener = vi.fn()
    const off = onUnauthorized(listener)
    const fetchMock = vi.fn(() => Promise.resolve(httpResponse(403)))
    vi.stubGlobal('fetch', fetchMock)
    const { conn, states } = connect()
    await flush()

    expect(states.at(-1)).toEqual(['unauthorized', 0])
    expect(listener).not.toHaveBeenCalled()
    vi.advanceTimersByTime(60_000)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    conn.stop()
    off()
  })

  it('restart() after an auth failure starts a new connection', async () => {
    vi.useFakeTimers()
    const pending = pendingResponse()
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(httpResponse(401))
      .mockResolvedValueOnce(pending.response)
      .mockResolvedValue(responseFrom([]))
    vi.stubGlobal('fetch', fetchMock)
    const off = onUnauthorized(vi.fn())
    const { conn, states } = connect()
    await flush()
    expect(states.at(-1)).toEqual(['unauthorized', 0])

    const before = states.length
    conn.restart()
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(states.at(-1)).toEqual(['live', 0])
    expect(states.slice(before)).toEqual(
      expect.arrayContaining([
        ['idle', 0],
        ['connecting', 0],
        ['live', 0],
      ]),
    )
    conn.stop()
    off()
  })

  it('reconnects on other HTTP errors (404/409/500)', async () => {
    vi.useFakeTimers()
    vi.spyOn(Math, 'random').mockReturnValue(0)
    for (const status of [404, 409, 500]) {
      const fetchMock = vi.fn(() => Promise.resolve(httpResponse(status)))
      vi.stubGlobal('fetch', fetchMock)
      const { conn, states } = connect()
      await flush()
      expect(states.at(-1), `status ${status}`).toEqual(['reconnecting', 1])
      conn.stop()
      vi.unstubAllGlobals()
    }
  })

  it('aborts the in-flight request on stop() and never reconnects', async () => {
    vi.useFakeTimers()
    const pending = pendingResponse()
    const fetchMock = vi.fn(() => Promise.resolve(pending.response))
    vi.stubGlobal('fetch', fetchMock)
    const { conn, states } = connect()
    await flush()

    conn.stop()
    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect((init.signal as AbortSignal).aborted).toBe(true)
    expect(states.at(-1)).toEqual(['idle', 0])

    pending.close()
    await flush()
    vi.advanceTimersByTime(60_000)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(states.some(([state]) => state === 'reconnecting')).toBe(false)
  })

  it('keeps backing off when a successful connection immediately ends (flapping)', async () => {
    vi.useFakeTimers()
    vi.spyOn(Math, 'random').mockReturnValue(0)
    const fetchMock = vi.fn(() => Promise.resolve(responseFrom([])))
    vi.stubGlobal('fetch', fetchMock)
    const { conn } = connect()
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(1)

    vi.advanceTimersByTime(500)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(2)

    // The second connection also opened successfully and ended immediately.
    // It must not reset the attempt counter: the next wait is 1000ms, not 500.
    vi.advanceTimersByTime(500)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    vi.advanceTimersByTime(500)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(3)
    conn.stop()
  })

  it('resets the attempt after a delivered event on a short connection', async () => {
    vi.useFakeTimers()
    vi.spyOn(Math, 'random').mockReturnValue(0)
    const short = pendingResponse()
    const fetchMock = vi
      .fn()
      .mockRejectedValueOnce(new Error('down'))
      .mockResolvedValueOnce(short.response)
      .mockResolvedValue(responseFrom([]))
    vi.stubGlobal('fetch', fetchMock)
    const { conn } = connect()
    await flush()

    vi.advanceTimersByTime(500)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(2)

    short.push('data: {"type":"x","data":{}}\n\n')
    await flush()
    short.close()
    await flush()

    // An event proves the stream works, so the next wait is back to 500ms.
    vi.advanceTimersByTime(499)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    vi.advanceTimersByTime(1)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(3)
    conn.stop()
  })

  it('resets the attempt after a connection stays up past the stability threshold', async () => {
    vi.useFakeTimers()
    vi.spyOn(Math, 'random').mockReturnValue(0)
    const longLived = pendingResponse()
    const fetchMock = vi
      .fn()
      .mockRejectedValueOnce(new Error('down'))
      .mockResolvedValueOnce(longLived.response)
      .mockResolvedValue(responseFrom([]))
    vi.stubGlobal('fetch', fetchMock)
    const { conn } = connect()
    await flush()

    vi.advanceTimersByTime(500)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(2)

    // No event, but the stream stayed open long enough to count as healthy.
    vi.advanceTimersByTime(10_000)
    longLived.close()
    await flush()

    vi.advanceTimersByTime(499)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    vi.advanceTimersByTime(1)
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(3)
    conn.stop()
  })

  it('restart() resets the attempt counter and reconnects immediately', async () => {
    vi.useFakeTimers()
    vi.spyOn(Math, 'random').mockReturnValue(0)
    const fetchMock = vi.fn(() => Promise.resolve(responseFrom([])))
    vi.stubGlobal('fetch', fetchMock)
    const { conn, states } = connect()
    await flush()
    expect(states.at(-1)).toEqual(['reconnecting', 1])

    const before = states.length
    conn.restart()
    await flush()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    // restart() stops (idle), then connects from attempt 0 instead of waiting
    // for the pending attempt-2 backoff.
    expect(states.slice(before)).toEqual(
      expect.arrayContaining([
        ['idle', 0],
        ['connecting', 0],
      ]),
    )
    expect(states.slice(before)).not.toContainEqual(['reconnecting', 2])
    conn.stop()
  })
})

describe('SseConnection frame cursor', () => {
  it('does not advance lastEventId for a malformed JSON frame', () => {
    const { conn, onEvent } = newConnection()
    feed(conn, 'id: 7\ndata: {"type":"message.created"}\n\n')
    expect(conn.getLastEventId()).toBe('7')

    feed(conn, 'id: 8\ndata: {not json\n\n')
    expect(conn.getLastEventId()).toBe('7')
    expect(onEvent).toHaveBeenCalledTimes(1)
  })

  it('advances lastEventId once the frame parses', () => {
    const { conn, onEvent } = newConnection()
    feed(conn, 'id: 9\ndata: {"type":"message.created"}\n\n')
    expect(conn.getLastEventId()).toBe('9')
    expect(onEvent).toHaveBeenCalledTimes(1)
  })

  it('keeps the SSE cursor update for an id-only block without emitting', () => {
    const { conn, onEvent } = newConnection()
    feed(conn, 'id: 10\n\n')
    expect(conn.getLastEventId()).toBe('10')
    expect(onEvent).not.toHaveBeenCalled()
  })

  it('ignores heartbeat comments', () => {
    const { conn, onEvent } = newConnection()
    feed(conn, ': ping\n\n')
    expect(conn.getLastEventId()).toBeUndefined()
    expect(onEvent).not.toHaveBeenCalled()
  })
})


describe('SseConnection viewId and id-less ui.navigate frames', () => {
  it('sends the same viewId on the initial request and every reconnect, preserving after and Authorization only', async () => {
    vi.useFakeTimers()
    vi.spyOn(Math, 'random').mockReturnValue(0)
    setAuthToken('tok-view')
    const first = pendingResponse()
    const second = pendingResponse()
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(first.response)
      .mockResolvedValueOnce(second.response)
    vi.stubGlobal('fetch', fetchMock)
    const { conn } = connect('view-abc:1')
    await flush()

    const initial = new URL(String(fetchMock.mock.calls[0]![0]), 'http://localhost')
    expect(initial.searchParams.get('viewId')).toBe('view-abc:1')
    expect(initial.searchParams.get('after')).toBe('0')
    expect(initial.searchParams.has('token')).toBe(false)
    expect((fetchMock.mock.calls[0]![1] as RequestInit).headers).toMatchObject({
      Authorization: 'Bearer tok-view',
    })

    first.push('id: 21\nevent: message.created\ndata: {"type":"message.created","data":{"x":1}}\n\n')
    await flush()
    first.close()
    await flush()
    vi.advanceTimersByTime(500)
    await flush()

    const reconnected = new URL(String(fetchMock.mock.calls[1]![0]), 'http://localhost')
    expect(reconnected.searchParams.get('viewId')).toBe('view-abc:1')
    expect(reconnected.searchParams.get('after')).toBe('21')
    expect(reconnected.searchParams.has('token')).toBe(false)
    expect((fetchMock.mock.calls[1]![1] as RequestInit).headers).toMatchObject({
      'Last-Event-ID': '21',
      Authorization: 'Bearer tok-view',
    })
    conn.stop()
    clearAuthToken()
  })

  it('parses an id-less event:message ui.navigate frame without changing the cursor', () => {
    const { conn, onEvent } = newConnection()
    feed(conn, 'id: 7\ndata: {"type":"message.created","data":{"x":1}}\n\n')
    expect(conn.getLastEventId()).toBe('7')

    feed(
      conn,
      'event: message\ndata: {"type":"ui.navigate","data":{"commandId":"c1","action":"push","to":"/agents/x#model"}}\n\n',
    )
    expect(conn.getLastEventId()).toBe('7')
    expect(onEvent).toHaveBeenCalledTimes(2)
    expect(onEvent).toHaveBeenLastCalledWith({
      id: undefined,
      type: 'ui.navigate',
      ts: undefined,
      data: { commandId: 'c1', action: 'push', to: '/agents/x#model' },
    })
  })

  it('does not replay an id-less navigate frame after disconnect/reconnect', async () => {
    vi.useFakeTimers()
    vi.spyOn(Math, 'random').mockReturnValue(0)
    const first = pendingResponse()
    const second = pendingResponse()
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(first.response)
      .mockResolvedValueOnce(second.response)
    vi.stubGlobal('fetch', fetchMock)
    const { conn, events } = connect('view-replay')
    await flush()

    first.push('id: 9\nevent: message.created\ndata: {"type":"message.created","data":{"x":1}}\n\n')
    first.push(
      'event: message\ndata: {"type":"ui.navigate","data":{"commandId":"c9","action":"push","to":"/target"}}\n\n',
    )
    await flush()
    expect(events.map((event) => event.type)).toEqual(['message.created', 'ui.navigate'])
    expect(conn.getLastEventId()).toBe('9')
    first.close()
    await flush()
    vi.advanceTimersByTime(500)
    await flush()
    // Reconnect resumes after the last ordinary event id; the no-id command is
    // not part of Last-Event-ID / after and is not replayed by the client.
    const reconnected = new URL(String(fetchMock.mock.calls[1]![0]), 'http://localhost')
    expect(reconnected.searchParams.get('after')).toBe('9')
    expect(reconnected.searchParams.get('viewId')).toBe('view-replay')
    expect(events).toHaveLength(2)
    conn.stop()
  })
})
