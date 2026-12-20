import { describe, expect, it, vi } from 'vitest'
import { SseConnection } from '../../src/api/sse'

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
