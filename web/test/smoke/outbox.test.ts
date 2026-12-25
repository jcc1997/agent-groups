import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { ChatImage } from '../../src/lib/chatImages'
import { outboxStorageKey, readOutbox, resetOutboxCacheForTests } from '../../src/lib/outbox'
import type { ReferenceCard } from '../../src/lib/referenceCards'
import { useRoomsStore } from '../../src/stores/rooms'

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

const IMAGE: ChatImage = { id: 'img-1', url: '/api/v1/images/img-1' }
const BOARD: ReferenceCard = { kind: 'board', issueId: 'iss-1', pageId: 'main', blockId: 'b_1', label: '决议' }

function sentMessage(over: Record<string, unknown> = {}) {
  return {
    id: 'msg-1',
    seq: 1,
    author: 'boss',
    authorKind: 'boss',
    kind: 'text',
    content: ['hi'],
    data: {},
    ...over,
  }
}

function postBodies(fetchMock: ReturnType<typeof vi.fn>): Record<string, unknown>[] {
  return fetchMock.mock.calls
    .filter(([, init]) => init && typeof (init as RequestInit).body === 'string')
    .map(([, init]) => JSON.parse(String((init as RequestInit).body)) as Record<string, unknown>)
}

beforeEach(() => {
  resetOutboxCacheForTests()
})

describe('per-room outbox persistence', () => {
  it('persists a failed send and restores it after a refresh with same clientRequestId and retry', async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce(
      envelope({ ok: false, error: { code: 'INTERNAL', message: 'boom' } }, 500),
    )
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()

    expect(
      await rooms.sendText('room-a', 'hi', {
        images: [IMAGE],
        reference: BOARD,
        mentions: ['cos'],
        threadRootId: 'root-1',
      }),
    ).toBe('boom')

    const failed = rooms.messagesOf('room-a').find((message) => message.failed)!
    expect(failed.errorText).toBe('boom')
    const stored = readOutbox('room-a')
    expect(stored).toHaveLength(1)
    expect(stored[0]).toMatchObject({
      clientRequestId: failed.clientRequestId,
      kind: 'text',
      content: ['hi'],
      images: [IMAGE],
      reference: BOARD,
      mentions: ['cos'],
      threadRootId: 'root-1',
      failed: true,
    })
    expect(JSON.parse(localStorage.getItem(outboxStorageKey('room-a'))!)).toMatchObject({ v: 1 })

    // Simulate a page refresh: new Pinia/store instance, same localStorage.
    setActivePinia(createPinia())
    const refreshed = useRoomsStore()
    fetchMock.mockResolvedValueOnce(ok({ messages: [], latestSeq: 0 }))
    await refreshed.loadMessages('room-a')

    const restored = refreshed.messagesOf('room-a')
    expect(restored).toHaveLength(1)
    expect(restored[0]).toMatchObject({
      id: failed.id,
      clientRequestId: failed.clientRequestId,
      content: ['hi'],
      images: [IMAGE],
      reference: BOARD,
      mentions: ['cos'],
      threadRootId: 'root-1',
      failed: true,
      pending: false,
      errorText: 'boom',
    })

    fetchMock.mockResolvedValueOnce(
      ok({ message: sentMessage({ id: 'msg-9', seq: 9, clientRequestId: failed.clientRequestId }) }),
    )
    expect(await refreshed.retry('room-a', restored[0]!.id)).toBeNull()
    const retryBody = postBodies(fetchMock).at(-1)!
    expect(retryBody.clientRequestId).toBe(failed.clientRequestId)
    expect(retryBody.data).toMatchObject({ images: [IMAGE], ref: expect.any(Object) })
    expect(readOutbox('room-a')).toEqual([])
  })

  it('turns an in-flight pending send into a retryable failure after refresh', async () => {
    let resolveFirst!: (response: Response) => void
    const first = new Promise<Response>((resolve) => {
      resolveFirst = resolve
    })
    const fetchMock = vi.fn().mockReturnValueOnce(first)
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()

    const pendingSend = rooms.sendText('room-p', 'still here')
    expect(rooms.messagesOf('room-p')[0]?.pending).toBe(true)
    expect(readOutbox('room-p')[0]).toMatchObject({ pending: true, content: ['still here'] })

    // Refresh while the request is still in flight.
    setActivePinia(createPinia())
    const refreshed = useRoomsStore()
    fetchMock.mockResolvedValueOnce(ok({ messages: [], latestSeq: 0 }))
    await refreshed.loadMessages('room-p')

    const restored = refreshed.messagesOf('room-p')[0]!
    expect(restored.pending).toBe(false)
    expect(restored.failed).toBe(true)
    expect(restored.errorText).toContain('刷新前还没发出去')
    expect(readOutbox('room-p')[0]).toMatchObject({ pending: false, failed: true })
    expect(readOutbox('room-p')[0]?.errorText).toContain('刷新前还没发出去')

    fetchMock.mockResolvedValueOnce(
      ok({ message: sentMessage({ id: 'msg-2', seq: 2, clientRequestId: restored.clientRequestId }) }),
    )
    expect(await refreshed.retry('room-p', restored.id)).toBeNull()
    const retryBody = postBodies(fetchMock).at(-1)!
    expect(retryBody.clientRequestId).toBe(restored.clientRequestId)
    expect(readOutbox('room-p')).toEqual([])

    resolveFirst(ok({ message: sentMessage({ id: 'old', seq: 1 }) }))
    await pendingSend
  })

  it('clears the outbox when the Hub echo with the same clientRequestId loads (no duplicate)', async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce(
      envelope({ ok: false, error: { code: 'INTERNAL', message: 'boom' } }, 500),
    )
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    await rooms.sendText('room-e', 'echo me')
    const failed = rooms.messagesOf('room-e').find((message) => message.failed)!

    setActivePinia(createPinia())
    const refreshed = useRoomsStore()
    fetchMock.mockResolvedValueOnce(
      ok({
        messages: [
          sentMessage({
            id: 'msg-hub',
            seq: 3,
            clientRequestId: failed.clientRequestId,
            content: ['echo me'],
          }),
        ],
        latestSeq: 3,
      }),
    )
    await refreshed.loadMessages('room-e')

    const list = refreshed.messagesOf('room-e')
    expect(list).toHaveLength(1)
    expect(list[0]).toMatchObject({ id: 'msg-hub', failed: false })
    expect(readOutbox('room-e')).toEqual([])
  })

  it('clears the outbox when an SSE echo with the same clientRequestId arrives', async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce(
      envelope({ ok: false, error: { code: 'INTERNAL', message: 'boom' } }, 500),
    )
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    await rooms.sendText('room-s', 'from sse')
    const failed = rooms.messagesOf('room-s').find((message) => message.failed)!

    rooms.applyIncomingMessage({
      roomId: 'room-s',
      message: {
        id: 'msg-sse',
        seq: 4,
        author: 'boss',
        authorKind: 'boss',
        kind: 'text',
        content: ['from sse'],
        clientRequestId: failed.clientRequestId,
      },
    })

    const list = rooms.messagesOf('room-s')
    expect(list).toHaveLength(1)
    expect(list[0]).toMatchObject({ id: 'msg-sse', failed: false })
    expect(readOutbox('room-s')).toEqual([])
  })

  it('deletes only the failed local message and its outbox record', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(ok({ messages: [sentMessage({ id: 'msg-existing', seq: 1, content: ['earlier'] })], latestSeq: 1 }))
      .mockResolvedValueOnce(envelope({ ok: false, error: { code: 'INTERNAL', message: 'boom' } }, 500))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    await rooms.loadMessages('room-d')
    await rooms.sendText('room-d', 'retry me')
    const failed = rooms.messagesOf('room-d').find((message) => message.failed)!
    expect(rooms.messagesOf('room-d')).toHaveLength(2)
    expect(readOutbox('room-d')).toHaveLength(1)

    expect(rooms.deleteLocal('room-d', failed.id)).toBe(true)
    expect(rooms.messagesOf('room-d').map((message) => message.id)).toEqual(['msg-existing'])
    expect(readOutbox('room-d')).toEqual([])
    // Deleting again does nothing; the Hub message is untouched.
    expect(rooms.deleteLocal('room-d', failed.id)).toBe(false)
    expect(rooms.deleteLocal('room-d', 'msg-existing')).toBe(false)
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it('clears the outbox after a successful send', async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce(ok({ message: sentMessage({ id: 'msg-ok', seq: 1 }) }))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    expect(await rooms.sendText('room-ok', 'hello')).toBeNull()
    expect(readOutbox('room-ok')).toEqual([])
    expect(localStorage.getItem(outboxStorageKey('room-ok'))).toBeNull()
  })

  it('ignores corrupt outbox storage without throwing', async () => {
    localStorage.setItem(outboxStorageKey('room-bad'), '{not json')
    localStorage.setItem(
      outboxStorageKey('room-bad-version'),
      JSON.stringify({ v: 99, messages: [{ clientRequestId: 'x', kind: 'text' }] }),
    )
    localStorage.setItem(
      outboxStorageKey('room-bad-entry'),
      JSON.stringify({ v: 1, messages: [{ kind: 'text', content: ['no cid'] }, { clientRequestId: 'cid', kind: 'text' }] }),
    )
    const fetchMock = vi.fn(async () => ok({ messages: [], latestSeq: 0 }))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()

    await rooms.loadMessages('room-bad')
    await rooms.loadMessages('room-bad-version')
    await rooms.loadMessages('room-bad-entry')

    expect(rooms.messagesOf('room-bad')).toEqual([])
    expect(rooms.messagesOf('room-bad-version')).toEqual([])
    expect(rooms.messagesOf('room-bad-entry')).toHaveLength(1)
    expect(readOutbox('room-bad')).toEqual([])
  })

  it('degrades to memory when storage is unavailable', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked')
    })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('quota')
    })
    const fetchMock = vi.fn().mockResolvedValueOnce(
      envelope({ ok: false, error: { code: 'INTERNAL', message: 'boom' } }, 500),
    )
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    await rooms.sendText('room-mem', 'kept in memory')

    expect(readOutbox('room-mem')).toHaveLength(1)

    setActivePinia(createPinia())
    const refreshed = useRoomsStore()
    fetchMock.mockResolvedValueOnce(ok({ messages: [], latestSeq: 0 }))
    await refreshed.loadMessages('room-mem')
    expect(refreshed.messagesOf('room-mem')).toHaveLength(1)
    expect(refreshed.messagesOf('room-mem')[0]?.failed).toBe(true)
  })
})
