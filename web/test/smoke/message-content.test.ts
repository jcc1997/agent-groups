import { describe, expect, it, vi } from 'vitest'
import { normalizeMessage, sendMessage, sendRequestDecision } from '../../src/api/rooms'
import { contentText, messageText } from '../../src/lib/messageContent'
import { useRoomsStore } from '../../src/stores/rooms'

function ok(data: unknown): Response {
  return {
    ok: true,
    status: 200,
    text: async () => JSON.stringify({ ok: true, data }),
  } as unknown as Response
}

describe('messageText', () => {
  it('joins text elements in order and ignores card objects', () => {
    expect(
      messageText({
        content: ['你好', { type: 'link', url: 'https://example.com' }, '，世界'],
      }),
    ).toBe('你好，世界')
    expect(contentText([{ type: 'request', kind: 'handback', body: '请确认' }, '可以'])).toBe('可以')
  })

  it('handles empty or missing content', () => {
    expect(messageText({ content: [] })).toBe('')
    expect(messageText({})).toBe('')
    expect(messageText(null)).toBe('')
    expect(messageText(undefined)).toBe('')
  })
})

describe('normalizeMessage content array', () => {
  it('keeps text strings and card objects as-is', () => {
    const link = { type: 'link', url: 'https://example.com', title: '卡片' }
    const decision = { type: 'decision', request: 'msg_31', approve: true }
    const msg = normalizeMessage({
      id: 'm1',
      seq: 1,
      author: 'boss',
      kind: 'text',
      content: ['看图', link, decision],
    })
    expect(msg.content).toEqual(['看图', link, decision])
    expect(msg.content[1]).toBe(link)
    expect(messageText(msg)).toBe('看图')
  })

  it('ignores the legacy text field and drops malformed content elements', () => {
    const msg = normalizeMessage({
      id: 'm2',
      seq: 2,
      author: 'boss',
      kind: 'text',
      text: 'legacy',
      content: ['ok', 123, null, { url: 'no-type' }],
    })
    expect(msg.content).toEqual(['ok'])
    expect('text' in msg).toBe(false)
    expect(messageText(msg)).toBe('ok')

    const legacyOnly = normalizeMessage({ id: 'm3', seq: 3, author: 'boss', kind: 'text', text: 'legacy only' })
    expect(legacyOnly.content).toEqual([])
  })
})

describe('sendMessage and sendRequestDecision send content arrays', () => {
  it('posts content without a text field', async () => {
    const content = ['你好', { type: 'link', url: 'https://example.com' }]
    const fetchMock = vi.fn().mockResolvedValue(
      ok({ message: { id: 'm1', seq: 1, kind: 'text', content } }),
    )
    vi.stubGlobal('fetch', fetchMock)

    const sent = await sendMessage('room-1', { kind: 'text', content, clientRequestId: 'c1' })

    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    const body = JSON.parse(String(init.body)) as Record<string, unknown>
    expect(body.content).toEqual(content)
    expect(body.text).toBeUndefined()
    expect(sent?.content).toEqual(content)
  })

  it('sendRequestDecision sends a decision content part and appends a rejection reason', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValue(ok({ message: { id: 'm2', seq: 2, kind: 'text', content: [{ type: 'decision', request: 'msg_31', approve: true }] } }))
    vi.stubGlobal('fetch', fetchMock)

    await sendRequestDecision('room-1', {
      request: 'msg_31',
      approve: true,
      clientRequestId: 'c2',
    })
    let [, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    let body = JSON.parse(String(init.body)) as Record<string, unknown>
    expect(body.kind).toBe('text')
    expect(body.content).toEqual([{ type: 'decision', request: 'msg_31', approve: true }])
    expect(body.text).toBeUndefined()
    expect(body.data).toBeUndefined()

    await sendRequestDecision('room-1', {
      request: 'msg_31',
      approve: false,
      reason: '需要补充测试',
      clientRequestId: 'c3',
    })
    ;[, init] = fetchMock.mock.calls[1] as [string, RequestInit]
    body = JSON.parse(String(init.body)) as Record<string, unknown>
    expect(body.content).toEqual([
      { type: 'decision', request: 'msg_31', approve: false },
      '需要补充测试',
    ])
  })

  it('rooms.sendText posts content: [text] and stores content optimistically', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValue(ok({ message: { id: 'm3', seq: 3, kind: 'text', content: ['hi'] } }))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()

    const pending = rooms.sendText('room-1', 'hi')
    expect(rooms.messagesOf('room-1')[0]?.content).toEqual(['hi'])
    expect(await pending).toBeNull()

    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    const body = JSON.parse(String(init.body)) as Record<string, unknown>
    expect(body.content).toEqual(['hi'])
    expect(body.text).toBeUndefined()
  })
})
