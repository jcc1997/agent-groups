import { effectScope, nextTick, ref } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useLeaderRoom } from '../../src/composables/useLeaderRoom'
import type { ChatImage } from '../../src/lib/chatImages'
import { readRoomDraft, resetDraftCacheForTests, writeRoomDraft, type RoomDraft } from '../../src/lib/drafts'
import type { LeaderView } from '../../src/lib/leaderView'
import { readOutbox, resetOutboxCacheForTests } from '../../src/lib/outbox'
import type { Route } from '../../src/types'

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

const REF_IMAGE: ChatImage = { id: 'img-1', url: '/api/v1/images/img-1' }
const BOARD = { kind: 'board', issueId: 'iss-1', pageId: 'main', blockId: 'b_1', label: '决议' } as const

const DRAFT_A: RoomDraft = {
  html: 'leader a input',
  images: [REF_IMAGE],
  reference: BOARD,
}
const DRAFT_B: RoomDraft = {
  html: 'leader b input',
  images: [],
  reference: null,
}

function leaderView(id: string, name: string, directRoomId: string): LeaderView {
  return { id, name, directRoomId, skillIds: [] } as unknown as LeaderView
}

function routeFor(leaderId: string): Route {
  return { name: 'leader', leaderId, room: 'direct' } as unknown as Route
}

beforeEach(() => {
  resetDraftCacheForTests()
  resetOutboxCacheForTests()
})

describe('useLeaderRoom per-room drafts and imageRefs send', () => {
  it('loads each room draft on leader switch, restores A, and sends restored image refs', async () => {
    writeRoomDraft('room-la', DRAFT_A)
    writeRoomDraft('room-lb', DRAFT_B)

    const fetchMock = vi.fn(async (input: string, init?: RequestInit) => {
      const url = String(input)
      if (url.includes('/rooms/room-la/messages') && init?.method === 'POST') {
        return ok({
          message: {
            id: 'msg-1',
            seq: 1,
            author: 'boss',
            authorKind: 'boss',
            kind: 'text',
            content: ['with image'],
            data: { images: [REF_IMAGE] },
          },
        })
      }
      if (url.includes('/rooms/') && url.includes('/messages')) return ok({ messages: [], latestSeq: 0 })
      if (url.match(/\/rooms\/[^/?]+(\?|$)/)) {
        const id = url.match(/\/rooms\/([^/?]+)/)?.[1] ?? 'room'
        return ok({ room: { id, kind: 'leader', status: 'open', latestSeq: 0, members: [] } })
      }
      if (url.includes('/rooms')) return ok({ rooms: [] })
      return ok({})
    })
    vi.stubGlobal('fetch', fetchMock)

    const leaderA = leaderView('leader-1', 'Leader One', 'room-la')
    const leaderB = leaderView('leader-2', 'Leader Two', 'room-lb')
    const currentLeader = ref<LeaderView>(leaderA)
    const scope = effectScope()
    const controller = scope.run(() =>
      useLeaderRoom({
        route: () => routeFor(currentLeader.value.id),
        leader: () => currentLeader.value,
        navigate: vi.fn(),
      }),
    )!
    await flushPromises()

    expect(controller.draft.value).toEqual(DRAFT_A)

    currentLeader.value = leaderB
    await nextTick()
    await flushPromises()
    expect(controller.draft.value).toEqual(DRAFT_B)

    currentLeader.value = leaderA
    await nextTick()
    await flushPromises()
    expect(controller.draft.value).toEqual(DRAFT_A)

    expect(
      await controller.send({ html: 'with image', text: 'with image', images: [], imageRefs: [REF_IMAGE] }),
    ).toBeNull()

    const postCall = fetchMock.mock.calls.find(
      ([url, init]) => String(url).includes('/rooms/room-la/messages') && init?.method === 'POST',
    )
    expect(postCall).toBeTruthy()
    const body = JSON.parse(String(postCall![1]!.body)) as Record<string, unknown>
    expect(body.data).toEqual({ images: [REF_IMAGE] })
    expect(readOutbox('room-la')).toEqual([])
    expect(readRoomDraft('room-la')).toEqual({ html: '', images: [], reference: null })
    scope.stop()
  })
})
