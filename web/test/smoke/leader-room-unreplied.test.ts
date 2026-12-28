import { effectScope, ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import { useLeaderRoom } from '../../src/composables/useLeaderRoom'
import type { LeaderView } from '../../src/lib/leaderView'
import { resetDraftCacheForTests } from '../../src/lib/drafts'
import { resetOutboxCacheForTests } from '../../src/lib/outbox'
import type { Route } from '../../src/types'

function leaderWith(
  status: string,
  agent: { statusRaw?: string; lastTurn?: { status?: string } } = {},
): LeaderView {
  return {
    id: 'leader-1',
    slug: 'leader-1',
    name: 'Leader',
    status,
    directRoomId: 'room-1',
    skillIds: [],
    unread: false,
    unreadCount: 0,
    archived: false,
    agent: {
      id: 'leader-1',
      status,
      statusRaw: agent.statusRaw ?? status,
      runtime: 'opencode',
      lastTurn: agent.lastTurn,
    },
  } as unknown as LeaderView
}

function controllerFor(leader: LeaderView) {
  resetDraftCacheForTests()
  resetOutboxCacheForTests()
  const current = ref(leader)
  const scope = effectScope()
  const controller = scope.run(() =>
    useLeaderRoom({
      route: () => ({ name: 'leader', leaderId: current.value.id, room: 'direct' }) as unknown as Route,
      leader: () => current.value,
      navigate: vi.fn(),
    }),
  )!
  return { controller, scope }
}

describe('useLeaderRoom unreplied', () => {
  it('treats explicit no_reply as silent, not unreplied', () => {
    const { controller, scope } = controllerFor(
      leaderWith('idle', { statusRaw: 'idle', lastTurn: { status: 'no_reply' } }),
    )
    expect(controller.unreplied.value).toBe(false)
    scope.stop()
  })

  it('keeps deliveredNoReply and status=unreplied as unreplied', () => {
    const delivered = controllerFor(
      leaderWith('idle', { statusRaw: 'idle', lastTurn: { status: 'deliveredNoReply' } }),
    )
    expect(delivered.controller.unreplied.value).toBe(true)
    delivered.scope.stop()

    const status = controllerFor(leaderWith('unreplied', { statusRaw: 'unreplied' }))
    expect(status.controller.unreplied.value).toBe(true)
    status.scope.stop()
  })
})
