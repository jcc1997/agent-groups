import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import Composer from '../../src/components/ui/Composer.vue'
import type { RoomDraft } from '../../src/lib/drafts'
import type { ReferenceCard } from '../../src/lib/referenceCards'
import type { ComposerPayload } from '../../src/types'

const REF_IMAGE = { id: 'img-1', url: '/api/v1/images/img-1' }
const BOARD: ReferenceCard = {
  kind: 'board',
  issueId: 'iss-1',
  pageId: 'main',
  blockId: 'b_1',
  label: '决议',
}

type ComposerExpose = { insertReference: (card: ReferenceCard) => void }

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

describe('Composer restored draft images and reference', () => {
  it('restores initial images/reference, reports draft changes and sends imageRefs', async () => {
    const onSend = vi.fn(async () => null)
    const onDraftChange = vi.fn<(draft: RoomDraft) => void>()
    const wrapper = mount(Composer, {
      props: {
        modelValue: 'hello',
        onUpdate: vi.fn(),
        onSend,
        allowImages: true,
        initialImages: [REF_IMAGE],
        initialReference: BOARD,
        onDraftChange,
      },
      attachTo: document.body,
    })
    await flushPromises()

    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toBe('决议')

    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    editor.innerHTML = 'hello edited'
    Object.defineProperty(editor, 'innerText', { configurable: true, get: () => 'hello edited' })
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    const latest = onDraftChange.mock.calls.at(-1)?.[0]
    expect(latest).toMatchObject({
      html: 'hello edited',
      images: [REF_IMAGE],
      reference: BOARD,
    })

    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()

    expect(onSend).toHaveBeenCalledTimes(1)
    const payload = onSend.mock.calls[0]![0] as ComposerPayload
    expect(payload.text).toBe('hello edited')
    expect(payload.images).toEqual([])
    expect(payload.imageRefs).toEqual([REF_IMAGE])
    expect(payload.reference).toMatchObject({ kind: 'board', issueId: 'iss-1' })
    // Successful send clears the restored attachments/reference and reports an empty draft.
    expect(wrapper.find('[data-testid="composer-attachment"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(false)
    expect(onDraftChange.mock.calls.at(-1)?.[0]).toMatchObject({
      html: '',
      images: [],
      reference: null,
    })
  })

  it('reports reference paste and removal through onDraftChange without touching text', async () => {
    const onSend = vi.fn()
    const onDraftChange = vi.fn<(draft: RoomDraft) => void>()
    const wrapper = mount(Composer, {
      props: { modelValue: '', onUpdate: vi.fn(), onSend, onDraftChange },
      attachTo: document.body,
    })
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    editor.dispatchEvent(pasteEvent('/projects/proj-1/knowledge/docs%2Fguide.md'))
    await flushPromises()
    expect(onDraftChange.mock.calls.at(-1)?.[0].reference).toMatchObject({
      kind: 'knowledge',
      root: 'project',
      projectId: 'proj-1',
      path: 'docs/guide.md',
    })

    await wrapper.get('[data-testid="composer-reference-remove"]').trigger('click')
    expect(onDraftChange.mock.calls.at(-1)?.[0].reference).toBeNull()
    expect(onSend).not.toHaveBeenCalled()
  })

  it('allows a restored reference-only send even with an empty editor', async () => {
    const onSend = vi.fn(async () => null)
    const wrapper = mount(Composer, {
      props: {
        modelValue: '',
        onUpdate: vi.fn(),
        onSend,
        initialReference: BOARD,
      },
    })
    await flushPromises()
    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()
    expect(onSend).toHaveBeenCalledTimes(1)
    expect((onSend.mock.calls[0]![0] as ComposerPayload).reference).toMatchObject({ kind: 'board' })
  })

  it('exposes insertReference for quoting cards from the message list', async () => {
    const onDraftChange = vi.fn<(draft: RoomDraft) => void>()
    const wrapper = mount(Composer, {
      props: { modelValue: '', onUpdate: vi.fn(), onSend: vi.fn(), onDraftChange },
    })
    ;(wrapper.vm as unknown as ComposerExpose).insertReference(BOARD)
    await flushPromises()
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toBe('决议')
    expect(onDraftChange.mock.calls.at(-1)?.[0].reference).toMatchObject({ kind: 'board' })
  })
})
