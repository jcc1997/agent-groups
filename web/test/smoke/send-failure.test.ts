import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, effectScope, h, nextTick, ref } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import BossRoom from '../../src/components/BossRoom.vue'
import MeetingRoomPage from '../../src/components/MeetingRoomPage.vue'
import Composer from '../../src/components/ui/Composer.vue'
import { useLeaderRoom, useBossRoom } from '../../src/composables/useLeaderRoom'
import type { ChatImage } from '../../src/lib/chatImages'
import {
  emptyRoomDraft,
  readRoomDraft,
  resetDraftCacheForTests,
  writeRoomDraft,
  type RoomDraft,
} from '../../src/lib/drafts'
import type { LeaderView } from '../../src/lib/leaderView'
import { readOutbox, resetOutboxCacheForTests } from '../../src/lib/outbox'
import type { ReferenceCard } from '../../src/lib/referenceCards'
import { useCoSStore } from '../../src/stores/cos'
import { useMeetingsStore } from '../../src/stores/meetings'
import { useRoomsStore } from '../../src/stores/rooms'
import { useUiStore } from '../../src/stores/ui'
import type { Agent, CoSInfo, ComposerPayload, Route } from '../../src/types'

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

function fail(message: string, status = 500): Response {
  return envelope({ ok: false, error: { code: 'INTERNAL', message } }, status)
}

const REF_IMAGE: ChatImage = { id: 'img-1', url: '/api/v1/images/img-1' }
const BOARD: ReferenceCard = {
  kind: 'board',
  issueId: 'iss-1',
  pageId: 'main',
  blockId: 'b_1',
  label: '决议',
}

function leaderView(id: string, name: string, directRoomId: string): LeaderView {
  return { id, name, directRoomId, skillIds: [] } as unknown as LeaderView
}

function routeFor(leaderId: string): Route {
  return { name: 'leader', leaderId, room: 'direct' } as unknown as Route
}

function genericFetch(postRoom: (url: string, init?: RequestInit) => Response | undefined) {
  return vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    if (url.includes('/images') && init?.method === 'POST') {
      return fail('disk full')
    }
    const custom = postRoom(url, init)
    if (custom) return custom
    if (url.includes('/rooms/') && url.includes('/messages')) return ok({ messages: [], latestSeq: 0 })
    if (url.match(/\/rooms\/[^/?]+(\?|$)/)) {
      const id = url.match(/\/rooms\/([^/?]+)/)?.[1] ?? 'room'
      return ok({ room: { id, kind: 'leader', status: 'open', latestSeq: 0, members: [] } })
    }
    if (url.includes('/rooms')) return ok({ rooms: [] })
    return ok({})
  })
}

type ComposerVm = { addFiles: (files: FileList | File[]) => void }

function buttonClick(wrapper: VueWrapper, selector: string): Promise<void> {
  return wrapper.get(selector).trigger('click')
}

async function waitFor(check: () => boolean, timeoutMs = 500): Promise<void> {
  const started = Date.now()
  while (!check()) {
    if (Date.now() - started > timeoutMs) throw new Error('waitFor timed out')
    await new Promise((resolve) => setTimeout(resolve, 5))
    await flushPromises()
  }
}

function setEditor(wrapper: VueWrapper, html: string, text: string): void {
  const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
  editor.innerHTML = html
  Object.defineProperty(editor, 'innerText', { configurable: true, get: () => text })
}

beforeEach(() => {
  resetDraftCacheForTests()
  resetOutboxCacheForTests()
})

describe('leader room send failure semantics', () => {
  it('clears composer and draft when sendText fails, leaves the failed message in conversation, and restores only the message after refresh', async () => {
    const fetchMock = genericFetch((url, init) => {
      if (url.includes('/rooms/room-la/messages') && init?.method === 'POST') return fail('boom')
      return undefined
    })
    vi.stubGlobal('fetch', fetchMock)

    const draft: RoomDraft = {
      html: 'hi there',
      images: [REF_IMAGE],
      reference: BOARD,
    }
    writeRoomDraft('room-la', draft)

    const currentLeader = ref(leaderView('leader-1', 'Leader One', 'room-la'))
    const scope = effectScope()
    const controller = scope.run(() =>
      useLeaderRoom({
        route: () => routeFor(currentLeader.value.id),
        leader: () => currentLeader.value,
        navigate: vi.fn(),
      }),
    )!
    await flushPromises()

    const onSend = vi.fn((payload: ComposerPayload) => controller.send(payload))
    const wrapper = mount(Composer, {
      props: {
        modelValue: controller.draft.value.html,
        initialImages: controller.draft.value.images,
        initialReference: controller.draft.value.reference,
        allowImages: true,
        onUpdate: (value: string) => controller.updateDraft(value),
        onDraftChange: (next: RoomDraft) => controller.updateDraftState(next),
        onSend,
      },
    })
    await flushPromises()
    setEditor(wrapper, 'hi there', 'hi there')

    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toBe('决议')

    await buttonClick(wrapper, '[data-testid="chat-send"]')
    await flushPromises()
    expect(await onSend.mock.results[0]?.value).toBeNull()

    // The optimistic failed message is in the room with its reason.
    const rooms = useRoomsStore()
    const failed = rooms.messagesOf('room-la').find((message) => message.failed)!
    expect(failed).toMatchObject({
      content: ['hi there'],
      images: [REF_IMAGE],
      reference: BOARD,
      failed: true,
      errorText: 'boom',
    })
    const failedView = controller.currentMessages.value.find((message) => message.id === failed.id)
    expect(failedView).toMatchObject({ failed: true, errorText: 'boom' })
    expect(readOutbox('room-la')).toHaveLength(1)
    // Failure is shown beside the message, not as a duplicate toast.
    expect(useUiStore().toasts.some((toast) => toast.text.includes('发送失败'))).toBe(false)

    // Input and draft are cleared so the same message is not duplicated.
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('')
    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(0)
    expect(controller.draft.value).toEqual(emptyRoomDraft())
    expect(readRoomDraft('room-la')).toEqual(emptyRoomDraft())

    // Refresh: the failed message returns from the outbox; the draft stays empty.
    wrapper.unmount()
    scope.stop()
    setActivePinia(createPinia())
    const refreshedRooms = useRoomsStore()
    fetchMock.mockImplementationOnce(async () => ok({ messages: [], latestSeq: 0 }))
    await refreshedRooms.loadMessages('room-la')
    const restored = refreshedRooms.messagesOf('room-la')
    expect(restored).toHaveLength(1)
    expect(restored[0]).toMatchObject({ failed: true, errorText: 'boom', content: ['hi there'] })
    expect(readRoomDraft('room-la')).toEqual(emptyRoomDraft())
  })

  it('keeps composer text/attachments/reference and adds no room message when image upload fails', async () => {
    let roomPostCalled = false
    const fetchMock = genericFetch((url, init) => {
      if (url.includes('/images') && init?.method === 'POST') return fail('disk full')
      if (url.includes('/rooms/room-la/messages') && init?.method === 'POST') {
        roomPostCalled = true
        return ok({ message: { id: 'msg-1', seq: 1, author: 'boss', kind: 'text', content: ['keep me'] } })
      }
      return undefined
    })
    vi.stubGlobal('fetch', fetchMock)
    writeRoomDraft('room-la', { html: 'keep me', images: [], reference: BOARD })

    const currentLeader = ref(leaderView('leader-1', 'Leader One', 'room-la'))
    const scope = effectScope()
    const controller = scope.run(() =>
      useLeaderRoom({
        route: () => routeFor(currentLeader.value.id),
        leader: () => currentLeader.value,
        navigate: vi.fn(),
      }),
    )!
    await flushPromises()

    const onSend = vi.fn((payload: ComposerPayload) => controller.send(payload))
    const wrapper = mount(Composer, {
      props: {
        modelValue: controller.draft.value.html,
        initialImages: controller.draft.value.images,
        initialReference: controller.draft.value.reference,
        allowImages: true,
        onUpdate: (value: string) => controller.updateDraft(value),
        onDraftChange: (next: RoomDraft) => controller.updateDraftState(next),
        onSend,
      },
    })
    await flushPromises()
    setEditor(wrapper, 'keep me', 'keep me')
    const file = new File([new Uint8Array([1, 2, 3])], 'shot.png', { type: 'image/png' })
    ;(wrapper.vm as unknown as ComposerVm).addFiles([file])
    await waitFor(() => controller.draft.value.images.length === 1)
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)
    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(true)

    await buttonClick(wrapper, '[data-testid="chat-send"]')
    await flushPromises()

    const result = await onSend.mock.results[0]?.value
    expect(result).toContain('图片上传失败')
    // Pre-send failure: input/draft remain intact so the user can retry.
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('keep me')
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toBe('决议')
    expect(controller.draft.value.html).toBe('keep me')
    expect(controller.draft.value.reference).toEqual(BOARD)
    expect(controller.draft.value.images).toHaveLength(1)
    expect(readRoomDraft('room-la').html).toBe('keep me')
    expect(roomPostCalled).toBe(false)
    expect(useRoomsStore().messagesOf('room-la')).toEqual([])
    expect(readOutbox('room-la')).toEqual([])
    scope.stop()
  })
})

describe('CoS Chat (BossRoom / useBossRoom) send failure semantics', () => {
  function setupBossStores(): void {
    const cosStore = useCoSStore()
    const agent = {
      id: 'cos',
      name: 'CoS',
      role: 'cos',
      runtime: 'dsh',
      status: 'idle',
      statusRaw: 'idle',
    } as Agent
    const info: CoSInfo = {
      agent,
      config: {},
      prompt: '',
      skills: [],
      currentRoomId: 'room-boss',
      roomId: 'room-boss',
      unreadCount: 0,
    }
    cosStore.info = info
  }

  it('clears composer/draft on room failure, shows reason + retry/delete in BossRoom, and restores only the message after refresh', async () => {
    setActivePinia(createPinia())
    setupBossStores()
    writeRoomDraft('room-boss', { html: 'boss hi', images: [REF_IMAGE], reference: BOARD })
    const fetchMock = genericFetch((url, init) => {
      if (url.includes('/rooms/room-boss/messages') && init?.method === 'POST') return fail('boom')
      return undefined
    })
    vi.stubGlobal('fetch', fetchMock)

    const cos = { id: 'cos', name: 'CoS', runtime: 'dsh', skills: [], status: 'idle', messages: [] }
    const Harness = defineComponent({
      setup() {
        const boss = useBossRoom()
        return () =>
          h(BossRoom, {
            cos,
            roomId: 'room-boss',
            messages: boss.messages.value,
            onSend: boss.send,
            onRetryMessage: boss.retrySend,
            onDeleteMessage: boss.deleteMessage,
          })
      },
    })

    const wrapper = mount(Harness)
    await flushPromises()
    setEditor(wrapper, 'boss hi', 'boss hi')
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toBe('决议')

    await buttonClick(wrapper, '[data-testid="chat-send"]')
    await waitFor(() => wrapper.find('.boss-msg-fail').exists())

    const failure = wrapper.get('.boss-msg-fail')
    expect(failure.text()).toContain('boom')
    expect(failure.find('[data-testid="message-retry"]').exists()).toBe(true)
    expect(failure.find('[data-testid="message-delete"]').exists()).toBe(true)
    expect(wrapper.find('.boss-send-error').exists()).toBe(false)
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('')
    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(0)
    expect(readRoomDraft('room-boss')).toEqual(emptyRoomDraft())
    expect(readOutbox('room-boss')).toHaveLength(1)

    // Refresh: new Pinia/store + remount. The failed message comes back from the
    // outbox and the draft/composer stay empty.
    wrapper.unmount()
    setActivePinia(createPinia())
    setupBossStores()
    const rooms = useRoomsStore()
    fetchMock.mockImplementationOnce(async () => ok({ messages: [], latestSeq: 0 }))
    await rooms.loadMessages('room-boss')
    const refreshed = mount(Harness)
    await flushPromises()
    expect(refreshed.get('.boss-msg-fail').text()).toContain('boom')
    expect((refreshed.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('')
    expect(refreshed.find('[data-testid="composer-reference"]').exists()).toBe(false)
    expect(refreshed.findAll('[data-testid="composer-attachment"]')).toHaveLength(0)
    expect(readRoomDraft('room-boss')).toEqual(emptyRoomDraft())
  })

  it('keeps composer content and adds no message when uploadImages fails in BossRoom', async () => {
    setActivePinia(createPinia())
    setupBossStores()
    writeRoomDraft('room-boss', { html: 'upload text', images: [REF_IMAGE], reference: BOARD })
    let roomPostCalled = false
    const fetchMock = genericFetch((url, init) => {
      if (url.includes('/images') && init?.method === 'POST') return fail('disk full')
      if (url.includes('/rooms/room-boss/messages') && init?.method === 'POST') {
        roomPostCalled = true
        return ok({ message: { id: 'msg-1', seq: 1, author: 'boss', kind: 'text', content: ['upload text'] } })
      }
      return undefined
    })
    vi.stubGlobal('fetch', fetchMock)
    const cos = { id: 'cos', name: 'CoS', runtime: 'dsh', skills: [], status: 'idle', messages: [] }
    const Harness = defineComponent({
      setup() {
        const boss = useBossRoom()
        return () =>
          h(BossRoom, {
            cos,
            roomId: 'room-boss',
            messages: boss.messages.value,
            onSend: boss.send,
            onRetryMessage: boss.retrySend,
            onDeleteMessage: boss.deleteMessage,
          })
      },
    })

    const wrapper = mount(Harness)
    await flushPromises()
    setEditor(wrapper, 'upload text', 'upload text')
    const file = new File([new Uint8Array([1, 2, 3])], 'shot.png', { type: 'image/png' })
    ;(wrapper.findComponent(Composer).vm as unknown as ComposerVm).addFiles([file])
    await waitFor(() => readRoomDraft('room-boss').images.length >= 1)
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(2)

    await buttonClick(wrapper, '[data-testid="chat-send"]')
    await waitFor(() => wrapper.find('.boss-send-error').exists())

    expect(wrapper.get('.boss-send-error').text()).toContain('图片上传失败')
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('upload text')
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(2)
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toBe('决议')
    expect(readRoomDraft('room-boss').html).toBe('upload text')
    expect(readRoomDraft('room-boss').reference).toEqual(BOARD)
    expect(roomPostCalled).toBe(false)
    expect(useRoomsStore().messagesOf('room-boss')).toEqual([])
    expect(readOutbox('room-boss')).toEqual([])
  })
})


describe('meeting room send failure semantics', () => {
  function seedMeeting(issueId?: string): void {
    const meetings = useMeetingsStore()
    meetings.details['m-1'] = {
      id: 'm-1',
      roomId: 'room-meet',
      title: 'Sync',
      status: 'open',
      issueId,
      participants: [{ agentId: 'leader-1', role: 'leader', name: 'Leader' }],
    }
  }

  function mountMeeting() {
    return mount(MeetingRoomPage, {
      props: {
        route: { name: 'meeting', meetingId: 'm-1', boardView: 'chat' } as Route,
        mobile: false,
        onNavigate: vi.fn(),
      },
      attachTo: document.body,
    })
  }

  it('clears composer and draft on sendText failure and keeps the failed message in the meeting conversation', async () => {
    seedMeeting()
    writeRoomDraft('room-meet', { html: 'meeting hi', images: [REF_IMAGE], reference: BOARD })
    let roomPostCalled = 0
    const fetchMock = genericFetch((url, init) => {
      if (url.includes('/rooms/room-meet/messages') && init?.method === 'POST') {
        roomPostCalled += 1
        return fail('boom')
      }
      return undefined
    })
    vi.stubGlobal('fetch', fetchMock)

    const wrapper = mountMeeting()
    await waitFor(() => wrapper.find('[data-testid="composer-reference-label"]').exists())
    setEditor(wrapper, 'meeting hi', 'meeting hi')
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)

    await buttonClick(wrapper, '[data-testid="chat-send"]')
    await waitFor(() => wrapper.find('.meeting-send-failed').exists())

    expect(roomPostCalled).toBe(1)
    const failedBlock = wrapper.get('.meeting-send-failed')
    expect(failedBlock.text()).toContain('boom')
    expect(failedBlock.find('[data-testid="message-retry"]').exists()).toBe(true)
    expect(failedBlock.find('[data-testid="message-delete"]').exists()).toBe(true)
    expect(wrapper.find('.meeting-send-error').exists()).toBe(false)
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('')
    expect(wrapper.find('[data-testid="composer-reference"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(0)
    expect(readRoomDraft('room-meet')).toEqual(emptyRoomDraft())
    expect(useRoomsStore().messagesOf('room-meet').some((message) => message.failed)).toBe(true)
    expect(readOutbox('room-meet')).toHaveLength(1)
    wrapper.unmount()
  })

  it('keeps composer content and adds no message when uploadImages fails in a meeting', async () => {
    seedMeeting('iss-1')
    Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 1440 })
    writeRoomDraft('room-meet', { html: 'upload meeting', images: [], reference: BOARD })
    let roomPostCalled = false
    const fetchMock = genericFetch((url, init) => {
      if (url.includes('/rooms/room-meet/messages') && init?.method === 'POST') {
        roomPostCalled = true
        return ok({ message: { id: 'msg-1', seq: 1, author: 'boss', kind: 'text', content: ['upload meeting'] } })
      }
      return undefined
    })
    vi.stubGlobal('fetch', fetchMock)

    const wrapper = mountMeeting()
    await waitFor(() => wrapper.find('[data-testid="composer-reference-label"]').exists())
    setEditor(wrapper, 'upload meeting', 'upload meeting')
    const file = new File([new Uint8Array([1, 2, 3])], 'shot.png', { type: 'image/png' })
    ;(wrapper.findComponent(Composer).vm as unknown as ComposerVm).addFiles([file])
    await waitFor(() => wrapper.findAll('[data-testid="composer-attachment"]').length === 1)

    await buttonClick(wrapper, '[data-testid="chat-send"]')
    await waitFor(() => wrapper.find('.meeting-send-error').exists())

    expect(wrapper.get('.meeting-send-error').text()).toContain('图片上传失败')
    expect((wrapper.get('[data-testid="chat-composer"]').element as HTMLElement).innerHTML).toBe('upload meeting')
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toBe('决议')
    expect(readRoomDraft('room-meet').html).toBe('upload meeting')
    expect(readRoomDraft('room-meet').reference).toEqual(BOARD)
    expect(roomPostCalled).toBe(false)
    expect(useRoomsStore().messagesOf('room-meet')).toEqual([])
    expect(readOutbox('room-meet')).toEqual([])
    wrapper.unmount()
  })
})
