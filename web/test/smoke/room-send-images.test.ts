import { describe, expect, it, vi } from 'vitest'
import { normalizeMessage } from '../../src/api/rooms'
import type { ChatImage } from '../../src/lib/chatImages'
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

function sentMessage(over: Record<string, unknown> = {}) {
  return {
    id: 'msg-1',
    seq: 1,
    author: 'boss',
    authorKind: 'boss',
    kind: 'text',
    content: [],
    data: { images: [IMAGE] },
    ...over,
  }
}

describe('message image normalization', () => {
  it('reads pool references from data.images', () => {
    const message = normalizeMessage(sentMessage())
    expect(message.images).toEqual([IMAGE])
  })

  it('keeps legacy inline data URLs readable', () => {
    const legacy = 'data:image/png;base64,AAAA'
    const message = normalizeMessage({ id: 'm', seq: 1, kind: 'text', content: [], data: { images: [legacy] } })
    expect(message.images).toEqual([{ url: legacy }])
  })

  it('reads a JSON-encoded data payload from older rows', () => {
    const message = normalizeMessage({
      id: 'm',
      seq: 1,
      kind: 'text',
      content: [],
      data: JSON.stringify({ images: [{ id: 'img-2', url: '/api/v1/images/img-2' }] }),
    })
    expect(message.images).toEqual([{ id: 'img-2', url: '/api/v1/images/img-2' }])
  })

  it('leaves messages without images untouched', () => {
    expect(normalizeMessage({ id: 'm', seq: 1, kind: 'text', content: ['hi'] }).images).toBeUndefined()
  })
})

describe('rooms store sends image references', () => {
  it('sends only references in the message data (no bytes)', async () => {
    const fetchMock = vi.fn().mockResolvedValue(ok({ message: sentMessage() }))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()

    const error = await rooms.sendText('room-1', '', { images: [IMAGE] })

    expect(error).toBeNull()
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/v1/rooms/room-1/messages')
    const body = JSON.parse(String(init.body)) as Record<string, unknown>
    expect(body.data).toEqual({ images: [IMAGE] })
    // An image-only message has no text field and no empty content array (omitEmpty).
    expect(body.text).toBeUndefined()
    expect(body.content).toBeUndefined()
    expect(body.clientRequestId).toBeTruthy()

    const messages = rooms.messagesOf('room-1')
    expect(messages).toHaveLength(1)
    expect(messages[0]!.images).toEqual([IMAGE])
  })

  it('drops the optimistic message when the send resolves', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(ok({ message: sentMessage({ id: 'msg-9', seq: 9 }) }))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()

    await rooms.sendText('room-1', 'look', { images: [IMAGE] })

    const messages = rooms.messagesOf('room-1')
    expect(messages).toHaveLength(1)
    expect(messages[0]!.id).toBe('msg-9')
    expect(messages[0]!.pending).toBeFalsy()
  })

  it('renders the same references after a reload (GET messages)', async () => {
    const fetchMock = vi.fn().mockResolvedValue(ok({ messages: [sentMessage()], latestSeq: 1 }))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()

    await rooms.loadMessages('room-1')

    expect(rooms.messagesOf('room-1')[0]!.images).toEqual([IMAGE])
  })

  it('does nothing for an empty text without images', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()

    await expect(rooms.sendText('room-1', '   ')).resolves.toBeNull()
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('keeps the references on a failed send so retry resends them', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(envelope({ ok: false, error: { code: 'INTERNAL', message: 'boom' } }, 500))
      .mockResolvedValueOnce(ok({ message: sentMessage({ id: 'msg-2', seq: 2 }) }))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()

    const error = await rooms.sendText('room-1', 'hi', { images: [IMAGE] })
    expect(error).toBe('boom')

    const failed = rooms.messagesOf('room-1').find((message) => message.failed)
    expect(failed?.data.images).toEqual([IMAGE])

    const retryError = await rooms.retry('room-1', failed!.id)
    expect(retryError).toBeNull()

    const retryBody = JSON.parse(String((fetchMock.mock.calls[1]![1] as RequestInit).body)) as Record<string, unknown>
    expect(retryBody.data).toEqual({ images: [IMAGE] })
    expect(retryBody.clientRequestId).toBe(failed!.clientRequestId)
  })
})
