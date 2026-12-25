import { nextTick, ref } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useRoomDraft } from '../../src/composables/useRoomDraft'
import {
  emptyRoomDraft,
  getDraft,
  readRoomDraft,
  resetDraftCacheForTests,
  roomDraftStorageKey,
  setDraft,
  writeRoomDraft,
  type RoomDraft,
} from '../../src/lib/drafts'
import type { ChatImage } from '../../src/lib/chatImages'
import type { ReferenceCard } from '../../src/lib/referenceCards'

const IMAGE: ChatImage = {
  id: 'img-1',
  url: '/api/v1/images/img-1',
  contentType: 'image/png',
  size: 123,
}
const BOARD: ReferenceCard = {
  kind: 'board',
  issueId: 'iss-1',
  pageId: 'main',
  blockId: 'b_1',
  label: '决议',
}

const DRAFT: RoomDraft = {
  html: '第一行<br>第二行',
  images: [IMAGE],
  reference: BOARD,
  mentions: ['cos'],
}

beforeEach(() => {
  resetDraftCacheForTests()
})

describe('structured per-room drafts', () => {
  it('round-trips text, image references, reference card and mentions under a versioned key', () => {
    writeRoomDraft('room-a', DRAFT)

    expect(readRoomDraft('room-a')).toEqual(DRAFT)
    const raw = localStorage.getItem(roomDraftStorageKey('room-a'))
    expect(raw).toBeTruthy()
    expect(JSON.parse(raw!)).toMatchObject({
      v: 1,
      html: DRAFT.html,
      images: [IMAGE],
      reference: { type: 'board', issueId: 'iss-1', pageId: 'main', blockId: 'b_1', label: '决议' },
      mentions: ['cos'],
    })
    // No base64 bytes are stored for image references.
    expect(raw).not.toContain('data:image')
  })

  it('isolates drafts per room scope', () => {
    const other: RoomDraft = { html: 'room b text', images: [], reference: null }
    writeRoomDraft('room-a', DRAFT)
    writeRoomDraft('room-b', other)

    expect(readRoomDraft('room-a')).toEqual(DRAFT)
    expect(readRoomDraft('room-b')).toEqual(other)
    expect(readRoomDraft('room-c')).toEqual(emptyRoomDraft())
  })

  it('clears the stored draft when emptied', () => {
    writeRoomDraft('room-a', DRAFT)
    writeRoomDraft('room-a', emptyRoomDraft())

    expect(readRoomDraft('room-a')).toEqual(emptyRoomDraft())
    expect(localStorage.getItem(roomDraftStorageKey('room-a'))).toBeNull()
  })

  it('discards corrupt or incompatible storage without throwing', () => {
    localStorage.setItem(roomDraftStorageKey('room-json'), '{bad json')
    expect(readRoomDraft('room-json')).toEqual(emptyRoomDraft())

    localStorage.setItem(roomDraftStorageKey('room-version'), JSON.stringify({ v: 99, html: 'old' }))
    expect(readRoomDraft('room-version')).toEqual(emptyRoomDraft())

    localStorage.setItem(
      roomDraftStorageKey('room-shape'),
      JSON.stringify({ v: 1, html: 123, images: 'nope', reference: 'nope' }),
    )
    expect(readRoomDraft('room-shape')).toEqual(emptyRoomDraft())

    localStorage.setItem(
      roomDraftStorageKey('room-mixed'),
      JSON.stringify({
        v: 1,
        html: '<p>ok</p>',
        images: [{ url: '/api/v1/images/img-2' }, { bogus: true }],
        reference: { type: 'hologram', id: 'x' },
      }),
    )
    expect(readRoomDraft('room-mixed')).toEqual({
      html: '<p>ok</p>',
      images: [{ url: '/api/v1/images/img-2' }],
      reference: null,
    })
  })

  it('degrades to memory when localStorage is unavailable', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked')
    })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked')
    })
    vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
      throw new Error('blocked')
    })

    expect(() => writeRoomDraft('room-mem', DRAFT)).not.toThrow()
    expect(readRoomDraft('room-mem')).toEqual(DRAFT)
    writeRoomDraft('room-mem', emptyRoomDraft())
    expect(readRoomDraft('room-mem')).toEqual(emptyRoomDraft())
  })

  it('keeps the legacy plain-text draft API working separately', () => {
    setDraft('leader:1:direct', 'half-written draft')
    expect(getDraft('leader:1:direct')).toBe('half-written draft')
    expect(localStorage.getItem('ag.draft.leader:1:direct')).toBe('half-written draft')
    expect(readRoomDraft('leader:1:direct')).toEqual(emptyRoomDraft())
  })
})

describe('useRoomDraft per-room switching', () => {
  it('loads the new room draft on key change and persists edits to that room only', async () => {
    const key = ref('room-a')
    const controller = useRoomDraft(() => key.value)
    await nextTick()
    expect(controller.draft.value).toEqual(emptyRoomDraft())

    controller.updateDraftHtml('draft a')
    controller.updateDraft(DRAFT)
    key.value = 'room-b'
    await nextTick()
    expect(controller.draft.value).toEqual(emptyRoomDraft())

    controller.updateDraftHtml('draft b')
    key.value = 'room-a'
    await nextTick()
    expect(controller.draft.value).toEqual(DRAFT)

    controller.clearDraft()
    expect(readRoomDraft('room-a')).toEqual(emptyRoomDraft())
    expect(readRoomDraft('room-b')).toEqual({ html: 'draft b', images: [], reference: null })
  })
})

