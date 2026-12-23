import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import Composer from '../../src/components/ui/Composer.vue'
import type { ReferenceCard } from '../../src/lib/referenceCards'
import { useRoomsStore } from '../../src/stores/rooms'
import type { ComposerPayload } from '../../src/types'

const BOARD_CARD: ReferenceCard = {
  kind: 'board',
  requirementId: 'req-1',
  pageId: 'main',
  blockId: 'b_1',
}

type ComposerVm = { insertReference: (card: ReferenceCard) => void }

function mountComposer(): { wrapper: VueWrapper; onSend: ReturnType<typeof vi.fn> } {
  const onSend = vi.fn()
  const wrapper = mount(Composer, {
    props: { modelValue: '', onUpdate: vi.fn(), onSend },
    attachTo: document.body,
  })
  return { wrapper, onSend }
}

function pasteEvent(text: string): Event {
  const event = new Event('paste', { bubbles: true, cancelable: true })
  Object.defineProperty(event, 'clipboardData', {
    value: {
      files: [],
      items: [],
      getData: (type: string) => (type === 'text/plain' ? text : ''),
    },
  })
  return event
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

describe('Composer reference attachment', () => {
  it('turns a pasted internal link into a removable reference chip', async () => {
    const { wrapper, onSend } = mountComposer()
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement

    editor.dispatchEvent(pasteEvent('/projects/proj-1/knowledge/docs%2Fguide.md'))
    await flushPromises()

    const chip = wrapper.get('[data-testid="composer-reference"]')
    expect(chip.text()).toContain('guide.md')
    // A reference-only message is sendable even with an empty editor.
    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()

    expect(onSend).toHaveBeenCalledTimes(1)
    const payload = onSend.mock.calls[0]![0] as ComposerPayload
    expect(payload.reference).toMatchObject({
      kind: 'knowledge',
      root: 'project',
      projectId: 'proj-1',
      path: 'docs/guide.md',
    })
    // A successful send clears the chip.
    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(false)
  })

  it('keeps the reference when the send fails', async () => {
    const onSend = vi.fn(() => '网络错误')
    const wrapper = mount(Composer, {
      props: { modelValue: '', onUpdate: vi.fn(), onSend },
      attachTo: document.body,
    })
    ;(wrapper.vm as unknown as ComposerVm).insertReference(BOARD_CARD)
    await flushPromises()

    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(true)
  })

  it('removes the chip without sending', async () => {
    const { wrapper, onSend } = mountComposer()
    ;(wrapper.vm as unknown as ComposerVm).insertReference(BOARD_CARD)
    await flushPromises()

    await wrapper.get('[data-testid="composer-reference-remove"]').trigger('click')
    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(false)
    expect(onSend).not.toHaveBeenCalled()
  })
})

describe('rooms store sends reference cards', () => {
  it('sends the canonical data.ref and keeps the optimistic card', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      ok({
        message: {
          id: 'msg-1',
          seq: 1,
          author: 'boss',
          authorKind: 'boss',
          kind: 'text',
          text: '',
          data: { ref: { type: 'board', requirementId: 'req-1', pageId: 'main', blockId: 'b_1' } },
        },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()

    const error = await rooms.sendText('room-1', '', { reference: BOARD_CARD })

    expect(error).toBeNull()
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/v1/rooms/room-1/messages')
    const body = JSON.parse(String(init.body)) as Record<string, unknown>
    expect(body.data).toEqual({
      ref: { type: 'board', requirementId: 'req-1', pageId: 'main', blockId: 'b_1' },
    })
    expect(body.text).toBeUndefined()
    expect(rooms.messagesOf('room-1')[0]!.reference).toMatchObject({ kind: 'board', requirementId: 'req-1' })
  })

  it('resends the reference on retry after a failure', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(envelope({ ok: false, error: { code: 'INTERNAL', message: 'boom' } }, 500))
      .mockResolvedValueOnce(ok({ message: { id: 'msg-2', seq: 2, author: 'boss', kind: 'text', text: '', data: {} } }))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()

    expect(await rooms.sendText('room-1', 'hi', { reference: BOARD_CARD })).toBe('boom')
    const failed = rooms.messagesOf('room-1').find((message) => message.failed)
    expect(failed).toBeTruthy()

    expect(await rooms.retry('room-1', failed!.id)).toBeNull()
    const retryBody = JSON.parse(String((fetchMock.mock.calls[1]![1] as RequestInit).body)) as Record<string, unknown>
    expect(retryBody.data).toEqual({
      ref: { type: 'board', requirementId: 'req-1', pageId: 'main', blockId: 'b_1' },
    })
    expect(retryBody.clientRequestId).toBe(failed!.clientRequestId)
  })
})
