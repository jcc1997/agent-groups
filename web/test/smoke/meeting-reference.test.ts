import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import BoardWorkspace from '../../src/components/BoardWorkspace.vue'
import {
  parseReference,
  parseReferenceLink,
  referenceData,
  type ReferenceCard,
} from '../../src/lib/referenceCards'
import { useRoomsStore } from '../../src/stores/rooms'
import type { ChatMessage, ComposerPayload } from '../../src/types'

/**
 * Meeting-room reference send entry (Stage 4): the meeting chat reuses the
 * Composer/ReferenceCard contract from the leader room. Quoting an existing
 * card refills the meeting composer, and the sent payload keeps the reference
 * all the way to rooms.sendText (data.ref).
 */
const BOARD_REF = { type: 'board', requirementId: 'req-1', pageId: 'main', blockId: 'b_1', label: '决议' }
const KNOWLEDGE_REF = { type: 'knowledge', root: 'project', projectId: 'proj-1', path: 'docs/guide.md' }
const FILE_REF = { type: 'file', id: 'img-1', label: '截图.png' }

const BOARD_CARD: ReferenceCard = { kind: 'board', requirementId: 'req-1', pageId: 'main', blockId: 'b_1', label: '决议' }

function message(id: string, text: string, reference?: ReferenceCard): ChatMessage {
  return { id, name: 'Leader', text, reference }
}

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

function mountWorkspace(props: Record<string, unknown>) {
  return mount(BoardWorkspace, {
    props: { draft: '', onUpdateDraft: vi.fn(), ...props },
    attachTo: document.body,
  })
}

afterEach(() => {
  Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 1024 })
})

describe('meeting reference cards keep the send contract', () => {
  it('round-trips board / knowledge / file refs through parse and referenceData', () => {
    expect(referenceData(parseReference(BOARD_REF)!)).toEqual(BOARD_REF)
    expect(referenceData(parseReference(KNOWLEDGE_REF)!)).toEqual(KNOWLEDGE_REF)
    expect(referenceData(parseReference(FILE_REF)!)).toEqual(FILE_REF)
  })

  it('ignores unknown and malformed refs without touching the message text', () => {
    expect(parseReference({ type: 'hologram', id: 'x' })).toBeUndefined()
    expect(parseReference({ type: 'board' })).toBeUndefined()
    expect(parseReference(JSON.stringify({ type: 'knowledge', root: 'project' }))).toBeUndefined()
    expect(parseReferenceLink('just some text')).toBeUndefined()
  })
})

describe('BoardWorkspace meeting chat reference entry', () => {
  it('quotes a board card into the discussion-only composer and sends it', async () => {
    const onSend = vi.fn()
    const wrapper = mountWorkspace({
      discussionOnly: true,
      messages: [message('m1', '', BOARD_CARD)],
      onSend,
    })

    await wrapper.get('[data-testid="reference-quote"]').trigger('click')
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toBe('决议')

    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()

    expect(onSend).toHaveBeenCalledTimes(1)
    const payload = onSend.mock.calls[0]![0] as ComposerPayload
    // Reference-only messages are sendable with an empty editor.
    expect(payload.text).toBe('')
    expect(payload.reference).toMatchObject({ kind: 'board', requirementId: 'req-1', pageId: 'main', blockId: 'b_1' })
    // A successful send clears the chip.
    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(false)
  })

  it('quotes a knowledge card into the desktop layout composer', async () => {
    Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 1440 })
    const onSend = vi.fn()
    const wrapper = mountWorkspace({
      messages: [message('m1', '', { kind: 'knowledge', root: 'project', projectId: 'proj-1', path: 'docs/guide.md' })],
      onSend,
    })
    // Desktop (≥1200) renders the discussion rail next to the board.
    expect(wrapper.find('.meeting-desktop').exists()).toBe(true)

    await wrapper.get('[data-testid="reference-quote"]').trigger('click')
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toBe('guide.md')

    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()

    expect((onSend.mock.calls[0]![0] as ComposerPayload).reference).toMatchObject({
      kind: 'knowledge',
      root: 'project',
      projectId: 'proj-1',
      path: 'docs/guide.md',
    })
  })

  it('keeps the chip when the send fails', async () => {
    const wrapper = mountWorkspace({
      discussionOnly: true,
      messages: [message('m1', '', BOARD_CARD)],
      onSend: vi.fn(() => '网络错误'),
    })

    await wrapper.get('[data-testid="reference-quote"]').trigger('click')
    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(true)
  })

  it('removes the chip without sending', async () => {
    const onSend = vi.fn()
    const wrapper = mountWorkspace({
      discussionOnly: true,
      messages: [message('m1', '', BOARD_CARD)],
      onSend,
    })

    await wrapper.get('[data-testid="reference-quote"]').trigger('click')
    await wrapper.get('[data-testid="composer-reference-remove"]').trigger('click')

    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(false)
    expect(onSend).not.toHaveBeenCalled()
  })

  it('does not offer a quote action in a closed (read-only) meeting', () => {
    const wrapper = mountWorkspace({
      discussionOnly: true,
      readonly: true,
      messages: [message('m1', '', BOARD_CARD)],
    })
    expect(wrapper.find('[data-testid="reference-quote"]').exists()).toBe(false)
  })

  it('still sends plain text when a message has no usable reference', async () => {
    const onSend = vi.fn()
    const wrapper = mountWorkspace({
      discussionOnly: true,
      messages: [message('m1', 'still here')],
      draft: 'hello',
      onSend,
    })

    expect(wrapper.get('[data-testid="message-text"]').text()).toContain('still here')
    expect(wrapper.find('[data-testid="reference-card"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="reference-quote"]').exists()).toBe(false)

    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()

    const payload = onSend.mock.calls[0]![0] as ComposerPayload
    expect(payload.text).toBe('hello')
    expect(payload.reference).toBeUndefined()
  })
})

describe('meeting send path reaches rooms.sendText with data.ref', () => {
  it('forwards a quoted file reference as the canonical data.ref', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      ok({
        message: {
          id: 'msg-1',
          seq: 1,
          author: 'boss',
          kind: 'text',
          text: '',
          data: { ref: { type: 'file', id: 'img-1' } },
        },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    const wrapper = mountWorkspace({
      discussionOnly: true,
      messages: [message('m1', '', { kind: 'file', id: 'img-1' })],
      onSend: (payload: ComposerPayload) => {
        void rooms.sendText('room-1', payload.text, { reference: payload.reference })
      },
    })

    await wrapper.get('[data-testid="reference-quote"]').trigger('click')
    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()

    expect(fetchMock.mock.calls.filter(([url]) => url === '/api/v1/rooms/room-1/messages')).toHaveLength(1)
    const [url, init] = fetchMock.mock.calls.find(
      ([callUrl]) => callUrl === '/api/v1/rooms/room-1/messages',
    ) as [string, RequestInit]
    expect(url).toBe('/api/v1/rooms/room-1/messages')
    const body = JSON.parse(String(init.body)) as Record<string, unknown>
    expect(body.data).toEqual({ ref: { type: 'file', id: 'img-1' } })
    expect(rooms.messagesOf('room-1')[0]!.reference).toMatchObject({ kind: 'file', id: 'img-1' })
  })
})
