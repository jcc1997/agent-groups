import { describe, expect, it, vi } from 'vitest'
import { useRoomsStore } from '../../src/stores/rooms'

const IMG = 'data:image/png;base64,AAAA'

function jsonResponse(payload: unknown): Response {
  return new Response(JSON.stringify(payload), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('rooms store image sending', () => {
  it('posts images inside message data and keeps them on the confirmed row', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse({
        ok: true,
        data: {
          message: {
            id: 'msg_1',
            seq: 1,
            author: 'boss',
            authorKind: 'boss',
            kind: 'text',
            text: '',
            data: { images: [IMG] },
            createdAt: '2026-12-19T00:00:00Z',
          },
        },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const store = useRoomsStore()

    const result = await store.sendText('room_1', '   ', { images: [IMG] })
    expect(result).toBeNull()

    const init = fetchMock.mock.calls[0]?.[1] as RequestInit
    const body = JSON.parse(String(init.body)) as {
      kind: string
      text: string
      data?: { images?: string[] }
    }
    expect(body.kind).toBe('text')
    // omitEmpty drops the blank text key; the server accepts image-only text.
    expect(body.text ?? '').toBe('')
    expect(body.data).toEqual({ images: [IMG] })

    const messages = store.messagesOf('room_1')
    expect(messages).toHaveLength(1)
    expect(messages[0]?.images).toEqual([IMG])
    expect(messages[0]?.pending).toBeFalsy()
  })

  it('does nothing for an empty message with no images', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    const store = useRoomsStore()
    expect(await store.sendText('room_1', '  ')).toBeNull()
    expect(fetchMock).not.toHaveBeenCalled()
  })
})
