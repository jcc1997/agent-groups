import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import BoardWorkspace from '../../src/components/BoardWorkspace.vue'
import BossRoom from '../../src/components/BossRoom.vue'
import MessageItem from '../../src/components/room/MessageItem.vue'
import Composer from '../../src/components/ui/Composer.vue'
import type { ChatMessage, CoS } from '../../src/types'
import type { LeaderMessage } from '../../src/lib/leaderView'
import type { ReferenceCard } from '../../src/lib/referenceCards'
import { readRoomDraft, resetDraftCacheForTests, roomDraftStorageKey, writeRoomDraft } from '../../src/lib/drafts'

const cos: CoS = {
  id: 'sec_1',
  name: 'CoS',
  runtime: 'dsh',
  skills: [],
  status: 'idle',
  messages: [],
}

const BOARD: ReferenceCard = {
  kind: 'board',
  issueId: 'iss-1',
  pageId: 'main',
  blockId: 'b_1',
  label: '决议',
}

type ComposerExpose = {
  addFiles: (files: FileList | File[]) => void
  insertReference: (card: ReferenceCard) => void
  getDraft: () => { html: string; images: { url: string }[]; reference: ReferenceCard | null }
}

function mountBoss(roomId: string, extra: Record<string, unknown> = {}) {
  return mount(BossRoom, {
    props: {
      cos,
      roomId,
      messages: [],
      onSend: vi.fn(async () => null),
      ...extra,
    },
  })
}

function setEditor(wrapper: VueWrapper, html: string, text: string): void {
  const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
  editor.innerHTML = html
  Object.defineProperty(editor, 'innerText', { configurable: true, get: () => text })
}

async function waitFor(check: () => boolean, timeoutMs = 500): Promise<void> {
  const started = Date.now()
  while (!check()) {
    if (Date.now() - started > timeoutMs) throw new Error('waitFor timed out')
    await new Promise((resolve) => setTimeout(resolve, 5))
    await flushPromises()
  }
}

beforeEach(() => {
  resetDraftCacheForTests()
})

describe('BossRoom per-room draft persistence (text + images + reference)', () => {
  it('loads room A draft, switches to B (empty), switches back and restores text/image/reference', async () => {
    writeRoomDraft('room-a', {
      html: 'hello room a',
      images: [{ id: 'img-1', url: '/api/v1/images/img-1' }],
      reference: BOARD,
    })
    writeRoomDraft('room-b', { html: 'hello room b', images: [], reference: null })

    const wrapper = mountBoss('room-a')
    await flushPromises()

    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('hello room a')
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toBe('决议')
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)

    await wrapper.setProps({ roomId: 'room-b' })
    await flushPromises()
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('hello room b')
    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(0)

    await wrapper.setProps({ roomId: 'room-a' })
    await flushPromises()
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('hello room a')
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toBe('决议')
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)
  })

  it('persists typed text, an attached image and a reference card across room switches and a remount', async () => {
    const onSend = vi.fn(async () => null)
    const wrapper = mountBoss('room-1', { onSend })
    await flushPromises()

    setEditor(wrapper, 'draft text', 'draft text')
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await flushPromises()
    expect(readRoomDraft('room-1').html).toBe('draft text')

    const composer = wrapper.findComponent(Composer)
    const vm = composer.vm as unknown as ComposerExpose
    const file = new File([new Uint8Array([1, 2, 3])], 'shot.png', { type: 'image/png' })
    vm.addFiles([file])
    await waitFor(() => readRoomDraft('room-1').images.length === 1)
    expect(readRoomDraft('room-1').images[0]?.url.startsWith('data:image/png;base64,')).toBe(true)

    vm.insertReference(BOARD)
    await flushPromises()
    expect(readRoomDraft('room-1')).toMatchObject({
      html: 'draft text',
      reference: BOARD,
    })
    expect(wrapper.find('[data-testid="composer-reference-label"]').text()).toBe('决议')
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)

    // Switch to another room: empty draft; switch back: everything restored.
    await wrapper.setProps({ roomId: 'room-2' })
    await flushPromises()
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('')
    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(0)

    await wrapper.setProps({ roomId: 'room-1' })
    await flushPromises()
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('draft text')
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toBe('决议')
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)

    // Simulated refresh: remount the room with the same storage.
    wrapper.unmount()
    const remounted = mountBoss('room-1', { onSend })
    await flushPromises()
    expect((remounted.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('draft text')
    expect(remounted.get('[data-testid="composer-reference-label"]').text()).toBe('决议')
    expect(remounted.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)

    // Successful send clears the stored draft and the composer.
    setEditor(remounted, 'draft text', 'draft text')
    await remounted.get('[data-testid="chat-composer"]').trigger('input')
    await remounted.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()

    expect(onSend).toHaveBeenCalledTimes(1)
    const payload = onSend.mock.calls[0]![0] as {
      text: string
      images: File[]
      reference?: ReferenceCard
    }
    expect(payload.text).toBe('draft text')
    expect(payload.images).toHaveLength(1)
    expect(payload.images[0]?.type).toBe('image/png')
    expect(payload.reference).toMatchObject({ kind: 'board', issueId: 'iss-1' })
    expect(readRoomDraft('room-1')).toEqual({ html: '', images: [], reference: null })
    expect(remounted.find('[data-testid="composer-reference"]').exists()).toBe(false)
    expect(remounted.findAll('[data-testid="composer-attachment"]')).toHaveLength(0)
  })

  it('sends restored uploaded image references (imageRefs) from a draft even with an empty editor', async () => {
    writeRoomDraft('room-ref', {
      html: '',
      images: [{ id: 'img-9', url: '/api/v1/images/img-9' }],
      reference: null,
    })
    const onSend = vi.fn(async () => null)
    const wrapper = mountBoss('room-ref', { onSend })
    await flushPromises()

    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()

    expect(onSend).toHaveBeenCalledTimes(1)
    const payload = onSend.mock.calls[0]![0] as { imageRefs?: { id?: string; url: string }[]; text: string }
    expect(payload.text).toBe('')
    expect(payload.imageRefs).toEqual([{ id: 'img-9', url: '/api/v1/images/img-9' }])
    expect(readRoomDraft('room-ref')).toEqual({ html: '', images: [], reference: null })
  })

  it('ignores corrupt stored draft data without crashing', async () => {
    localStorage.setItem(roomDraftStorageKey('room-corrupt'), '{broken')
    const wrapper = mountBoss('room-corrupt')
    await flushPromises()

    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('')
    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(0)

    // The room remains usable after discarding the corrupt draft.
    localStorage.setItem(roomDraftStorageKey('room-corrupt'), JSON.stringify({ v: 1, html: 'recovered', images: [], reference: null }))
    await wrapper.setProps({ roomId: 'room-corrupt-2' })
    await wrapper.setProps({ roomId: 'room-corrupt' })
    await flushPromises()
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('recovered')
  })
})

describe('meeting room composer draft restore', () => {
  it('hands restored draft text/images/reference to the meeting Composer', async () => {
    const wrapper = mount(BoardWorkspace, {
      props: {
        discussionOnly: true,
        messages: [],
        draft: 'meeting draft',
        draftKey: 'room-meeting',
        initialImages: [{ id: 'img-2', url: '/api/v1/images/img-2' }],
        initialReference: BOARD,
        onUpdateDraft: vi.fn(),
        onDraftChange: vi.fn(),
        onSend: vi.fn(),
      },
    })
    await flushPromises()

    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('meeting draft')
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toBe('决议')
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)
  })
})

describe('failed message actions in conversation', () => {
  const failedMessage: LeaderMessage = {
    id: 'local_cid-1',
    from: 'boss',
    name: '你',
    text: 'oops',
    seq: 0,
    failed: true,
    errorText: '网络错误',
  }

  it('BossRoom shows the failure reason plus retry and delete actions', async () => {
    const onRetryMessage = vi.fn()
    const onDeleteMessage = vi.fn()
    const wrapper = mountBoss('room-f', {
      messages: [failedMessage],
      onRetryMessage,
      onDeleteMessage,
    })
    await flushPromises()

    expect(wrapper.get('.boss-msg-fail').text()).toContain('网络错误')
    await wrapper.get('[data-testid="message-delete"]').trigger('click')
    expect(onDeleteMessage).toHaveBeenCalledWith('local_cid-1')
    expect(onRetryMessage).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="message-retry"]').trigger('click')
    expect(onRetryMessage).toHaveBeenCalledWith('local_cid-1')
  })

  it('MessageItem shows the failure reason and exposes retry/delete callbacks', async () => {
    const onRetrySend = vi.fn()
    const onDeleteSend = vi.fn()
    const chat: ChatMessage = {
      id: 'local_cid-2',
      name: '你',
      author: 'boss',
      authorKind: 'boss',
      text: 'oops',
      content: ['oops'],
      data: {},
      seq: 0,
      kind: 'text',
      failed: true,
      errorText: 'boom',
    }
    const wrapper = mount(MessageItem, {
      props: {
        message: chat,
        agent: { id: 'leader-1', name: 'Leader', role: 'leader', runtime: 'dsh', status: 'idle', statusRaw: 'idle' },
        decisions: new Map(),
        onDecide: vi.fn(),
        onRetrySend,
        onDeleteSend,
      },
    })

    expect(wrapper.get('.msg-failure').text()).toContain('boom')
    await wrapper.get('[data-testid="message-delete"]').trigger('click')
    expect(onDeleteSend).toHaveBeenCalledWith('local_cid-2')
    await wrapper.get('[data-testid="message-retry"]').trigger('click')
    expect(onRetrySend).toHaveBeenCalledWith('local_cid-2')
  })

  it('marks pending messages with the light pending style class', async () => {
    const pendingMessage: LeaderMessage = {
      id: 'local_cid-3',
      from: 'boss',
      name: '你',
      text: 'sending',
      seq: 0,
      pending: true,
    }
    const wrapper = mountBoss('room-p', { messages: [pendingMessage] })
    await flushPromises()
    expect(wrapper.get('[data-testid="message-item"]').classes()).toContain('pending')
  })
})
