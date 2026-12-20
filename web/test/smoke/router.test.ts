import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Room } from '../../src/api/types'
import { getRoom } from '../../src/api/rooms'
import router from '../../src/router'

vi.mock('../../src/api/rooms', () => ({ getRoom: vi.fn() }))

const getRoomMock = vi.mocked(getRoom)

function acceptanceRoom(overrides: Partial<Room> = {}): Room {
  return {
    id: 'room-a',
    kind: 'acceptance',
    status: 'open',
    latestSeq: 0,
    members: ['boss', 'leader-a'],
    ...overrides,
  }
}

// The old acceptance-room links are pure redirects now. Their query may carry
// the one-time `?token=` from an access URL: losing it strands the boss on the
// login page, so every redirect hop must keep it.
describe('legacy room redirects keep the query string', () => {
  beforeEach(async () => {
    getRoomMock.mockReset()
    await router.replace('/leaders')
  })

  it('keeps the one-time token when a legacy acceptance room resolves to its Leader', async () => {
    getRoomMock.mockResolvedValue(acceptanceRoom({ agentId: 'leader-a' }))
    await router.push('/rooms/acceptance/room-a?token=abc123&from=bookmark')
    expect(router.currentRoute.value.path).toBe('/leaders/leader-a/direct')
    expect(router.currentRoute.value.query).toEqual({ token: 'abc123', from: 'bookmark' })
  })

  it('keeps the one-time token when the legacy acceptance room cannot be read', async () => {
    getRoomMock.mockRejectedValue(new Error('NOT_FOUND'))
    await router.push('/rooms/acceptance/room-missing?token=def456')
    expect(router.currentRoute.value.path).toBe('/leaders')
    expect(router.currentRoute.value.query).toEqual({ token: 'def456' })
  })

  it('keeps the one-time token on deeper legacy acceptance links', async () => {
    await router.push('/rooms/acceptance/room-a/messages?token=ghi789')
    expect(router.currentRoute.value.path).toBe('/leaders')
    expect(router.currentRoute.value.query).toEqual({ token: 'ghi789' })
    expect(getRoomMock).not.toHaveBeenCalled()
  })
})
