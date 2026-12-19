import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import WorkingIndicator from '../../src/components/room/WorkingIndicator.vue'
import { useWorkingStore } from '../../src/stores/working'

const leaderStart = {
  agentId: 'leader-1',
  agentName: 'Leader One',
  role: 'leader',
  roomId: 'room-a',
  working: true,
  reason: 'turn.started',
  at: '2026-12-19T10:00:00Z',
  since: '2026-12-19T10:00:00Z',
}

const niumaStart = {
  agentId: 'niuma-1',
  agentName: 'Niuma One',
  role: 'niuma',
  roomId: 'room-a',
  working: true,
  reason: 'turn.started',
  at: '2026-12-19T10:00:01Z',
  since: '2026-12-19T10:00:01Z',
}

describe('working store: SSE agent.working lifecycle', () => {
  it('starts, dedupes, scopes by room, moves on site change and clears independently', () => {
    const store = useWorkingStore()
    expect(store.agentsInRoom('room-a')).toEqual([])

    store.applyEvent(leaderStart)
    expect(store.agentsInRoom('room-a').map((agent) => agent.agentId)).toEqual(['leader-1'])
    expect(store.agentsInRoom('room-b')).toEqual([])
    const entry = store.agentsInRoom('room-a')[0]
    expect(entry.agentName).toBe('Leader One')
    expect(entry.role).toBe('leader')
    expect(entry.since).toBe('2026-12-19T10:00:00Z')

    // Duplicate start (e.g. repeat turn signal) never duplicates the indicator.
    store.applyEvent({ ...leaderStart, reason: 'status:running' })
    expect(store.agentsInRoom('room-a')).toHaveLength(1)

    // Multiple agents in the same room show independently.
    store.applyEvent(niumaStart)
    expect(store.agentsInRoom('room-a').map((agent) => agent.agentId).sort()).toEqual(['leader-1', 'niuma-1'])

    // A working agent's current-site move relocates only that agent.
    store.applySiteChange('leader-1', 'room-b')
    expect(store.agentsInRoom('room-a').map((agent) => agent.agentId)).toEqual(['niuma-1'])
    expect(store.agentsInRoom('room-b').map((agent) => agent.agentId)).toEqual(['leader-1'])

    // Clearing one leaves the other agent's indicator in place.
    store.applyEvent({ agentId: 'leader-1', working: false, roomId: 'room-b', reason: 'turn.finished' })
    expect(store.agentsInRoom('room-b')).toEqual([])
    expect(store.agentsInRoom('room-a').map((agent) => agent.agentId)).toEqual(['niuma-1'])
    expect(store.isWorking('leader-1')).toBe(false)
    expect(store.isWorking('niuma-1')).toBe(true)

    // state-style payloads and malformed payloads.
    store.applyEvent({ agentId: 'niuma-1', state: 'idle' })
    expect(store.agentsInRoom('room-a')).toEqual([])
    store.applyEvent({ agentId: 'niuma-1', state: 'working', roomId: 'room-a' })
    expect(store.agentsInRoom('room-a')).toHaveLength(1)
    store.applyEvent({ working: true, roomId: 'room-a' })
    store.applyEvent({ agentId: 'niuma-1', working: true })
    expect(store.agentsInRoom('room-a').map((agent) => agent.agentId)).toEqual(['niuma-1'])
  })

  it('clears all indicators on SSE disconnect/reset and clearAgent is scoped', () => {
    const store = useWorkingStore()
    store.applyEvent(leaderStart)
    store.applyEvent(niumaStart)
    store.clearAgent('leader-1')
    expect(store.agentsInRoom('room-a').map((agent) => agent.agentId)).toEqual(['niuma-1'])
    store.clearAll()
    expect(store.agentsInRoom('room-a')).toEqual([])
    expect(store.byAgent).toEqual({})
    store.applyEvent(leaderStart)
    store.reset()
    expect(store.byAgent).toEqual({})
  })
})

describe('working store: reload reconciliation from the hub projection', () => {
  it('shows only agents the hub marks working, at their current site room', () => {
    const store = useWorkingStore()
    const requestedAt = Date.now() - 1000
    store.reconcileAgents(
      [
        { id: 'leader-1', name: 'Leader One', role: 'leader', status: 'busy', currentRoomId: 'room-a', working: true, workingRoomId: 'room-a' },
        // Persisted status busy but the hub cleared the indicator (e.g. after
        // disconnect/error): must NOT show a stale pill.
        { id: 'leader-stale', name: 'Stale Leader', role: 'leader', status: 'busy', currentRoomId: 'room-a', working: false },
        { id: 'niuma-1', name: 'Niuma One', role: 'niuma', status: 'idle', currentRoomId: 'office-1', working: false },
      ],
      requestedAt,
    )
    expect(store.agentsInRoom('room-a').map((agent) => agent.agentId)).toEqual(['leader-1'])
    expect(store.agentsInRoom('office-1')).toEqual([])

    // While the turn keeps running, a meting move / new current site is used.
    store.reconcileAgents(
      [
        { id: 'leader-1', name: 'Leader One', role: 'leader', status: 'busy', currentRoomId: 'meeting-1', working: true, workingRoomId: 'room-a' },
        { id: 'niuma-1', name: 'Niuma One', role: 'niuma', status: 'busy', currentRoomId: 'meeting-1', working: true, workingRoomId: 'meeting-1' },
      ],
      Date.now() - 1000,
    )
    expect(store.agentsInRoom('room-a')).toEqual([])
    expect(store.agentsInRoom('meeting-1').map((agent) => agent.agentId).sort()).toEqual(['leader-1', 'niuma-1'])

    // Idle / cleared reload removes everything, including agents no longer listed.
    store.reconcileAgents(
      [
        { id: 'leader-1', name: 'Leader One', role: 'leader', status: 'idle', currentRoomId: 'meeting-1', working: false },
        { id: 'niuma-1', name: 'Niuma One', role: 'niuma', status: 'idle', currentRoomId: 'meeting-1', working: false },
      ],
      Date.now() - 1000,
    )
    expect(store.byAgent).toEqual({})
  })

  it('reconciles the secretary separately and keeps its entry across agents reload', () => {
    const store = useWorkingStore()
    store.reconcileAgents(
      [
        { id: 'leader-1', name: 'Leader One', role: 'leader', status: 'busy', currentRoomId: 'meeting-1', working: true },
      ],
      Date.now() - 1000,
    )
    // Secretary is not in GET /agents: reconcileSecretary adds it for meetings.
    store.reconcileSecretary(
      { id: 'secretary', name: 'Old Humpy', role: 'secretary', status: 'busy', currentRoomId: 'meeting-1', working: true, workingRoomId: 'meeting-1' },
      Date.now() - 1000,
    )
    expect(store.agentsInRoom('meeting-1').map((agent) => agent.agentId).sort()).toEqual(['leader-1', 'secretary'])
    // A later agents refresh must not drop the secretary's indicator.
    store.reconcileAgents(
      [
        { id: 'leader-1', name: 'Leader One', role: 'leader', status: 'busy', currentRoomId: 'meeting-1', working: true },
      ],
      Date.now() - 1000,
    )
    expect(store.agentsInRoom('meeting-1').map((agent) => agent.agentId).sort()).toEqual(['leader-1', 'secretary'])
    // Idle secretary removes only its indicator.
    store.reconcileSecretary(
      { id: 'secretary', name: 'Old Humpy', role: 'secretary', status: 'idle', currentRoomId: 'meeting-1', working: false },
      Date.now() - 1000,
    )
    expect(store.agentsInRoom('meeting-1').map((agent) => agent.agentId)).toEqual(['leader-1'])
  })

  it('prefers the current site currentRoomId over a stale workingRoomId during reconcile', () => {
    const store = useWorkingStore()
    store.reconcileAgents(
      [
        {
          id: 'leader-1',
          name: 'Leader One',
          role: 'leader',
          status: 'busy',
          currentRoomId: 'meeting-2',
          working: true,
          workingRoomId: 'room-old',
        },
      ],
      Date.now() - 1000,
    )
    expect(store.agentsInRoom('room-old')).toEqual([])
    expect(store.agentsInRoom('meeting-2').map((agent) => agent.agentId)).toEqual(['leader-1'])
    // Fallback only when the snapshot has no currentRoomId.
    store.reconcileAgents(
      [
        {
          id: 'leader-1',
          name: 'Leader One',
          role: 'leader',
          status: 'busy',
          currentRoomId: undefined,
          working: true,
          workingRoomId: 'room-fallback',
        },
      ],
      Date.now() - 1000,
    )
    expect(store.agentsInRoom('meeting-2')).toEqual([])
    expect(store.agentsInRoom('room-fallback').map((agent) => agent.agentId)).toEqual(['leader-1'])
  })

  it('never lets an older REST snapshot overwrite a newer live event (reload race)', () => {
    const store = useWorkingStore()
    const requestStartedAt = Date.now() - 5000
    // Live start arrived after the request started → snapshot saying idle must not clear it.
    store.applyEvent(leaderStart)
    store.reconcileAgents(
      [{ id: 'leader-1', name: 'Leader One', role: 'leader', status: 'idle', currentRoomId: 'room-a', working: false }],
      requestStartedAt,
    )
    expect(store.agentsInRoom('room-a')).toHaveLength(1)

    // Live clear arrived after a stale snapshot saying working → snapshot must not resurrect it.
    store.applyEvent({ agentId: 'leader-1', working: false, reason: 'turn.finished' })
    store.reconcileAgents(
      [{ id: 'leader-1', name: 'Leader One', role: 'leader', status: 'busy', currentRoomId: 'room-a', working: true, workingRoomId: 'room-a' }],
      requestStartedAt,
    )
    expect(store.agentsInRoom('room-a')).toEqual([])

    // A snapshot requested after the live event is authoritative (normal reload).
    store.reconcileAgents(
      [{ id: 'leader-1', name: 'Leader One', role: 'leader', status: 'busy', currentRoomId: 'room-a', working: true }],
      Date.now() + 1000,
    )
    expect(store.agentsInRoom('room-a')).toHaveLength(1)
  })
})

describe('WorkingIndicator.vue (transient room pill, not a message)', () => {
  it('renders avatar + name + 干活中 for agents working in its room and clears reactively', async () => {
    const store = useWorkingStore()
    const wrapper = mount(WorkingIndicator, { props: { roomId: 'room-a' } })
    expect(wrapper.find('[data-testid="working-indicator"]').exists()).toBe(false)

    store.applyEvent(leaderStart)
    await nextTick()
    const indicator = wrapper.get('[data-testid="working-indicator"]')
    expect(indicator.attributes('data-room-id')).toBe('room-a')
    expect(indicator.attributes('data-count')).toBe('1')
    expect(indicator.attributes('role')).toBe('status')
    const agent = wrapper.get('[data-testid="working-agent"]')
    expect(agent.attributes('data-agent-id')).toBe('leader-1')
    expect(agent.attributes('data-agent-role')).toBe('leader')
    expect(agent.text()).toContain('Leader One')
    expect(agent.text()).toContain('干活中')
    expect(agent.find('img.avatar-img').exists()).toBe(true)
    // Not a chat message: no message item class/testid and no bubble text node.
    expect(wrapper.find('[data-testid="message-item"]').exists()).toBe(false)
    expect(wrapper.find('.message-item').exists()).toBe(false)
    expect(wrapper.find('.msg').exists()).toBe(false)

    // Second agent in the same room renders independently.
    store.applyEvent(niumaStart)
    await nextTick()
    expect(wrapper.get('[data-testid="working-indicator"]').attributes('data-count')).toBe('2')
    expect(wrapper.findAll('[data-testid="working-agent"]').map((node) => node.attributes('data-agent-id'))).toEqual([
      'leader-1',
      'niuma-1',
    ])
    expect(wrapper.findAll('[data-testid="working-agent"]')[1].attributes('data-agent-role')).toBe('niuma')

    // Agents working in another room are never rendered here.
    store.applyEvent({ agentId: 'other-leader', agentName: 'Other', role: 'leader', roomId: 'room-b', working: true })
    await nextTick()
    expect(wrapper.findAll('[data-testid="working-agent"]')).toHaveLength(2)

    // Clear one; then the last one removes the indicator element entirely.
    store.applyEvent({ agentId: 'leader-1', working: false, reason: 'turn.finished' })
    await nextTick()
    expect(wrapper.findAll('[data-testid="working-agent"]').map((node) => node.attributes('data-agent-id'))).toEqual(['niuma-1'])
    store.applyEvent({ agentId: 'niuma-1', working: false, reason: 'turn.finished' })
    await nextTick()
    expect(wrapper.find('[data-testid="working-indicator"]').exists()).toBe(false)
  })

  it('is scoped to its own room across a site move', async () => {
    const store = useWorkingStore()
    const roomA = mount(WorkingIndicator, { props: { roomId: 'room-a' } })
    const roomB = mount(WorkingIndicator, { props: { roomId: 'room-b' } })
    store.applyEvent(leaderStart)
    await nextTick()
    expect(roomA.find('[data-testid="working-indicator"]').exists()).toBe(true)
    expect(roomB.find('[data-testid="working-indicator"]').exists()).toBe(false)

    store.applySiteChange('leader-1', 'room-b')
    await nextTick()
    expect(roomA.find('[data-testid="working-indicator"]').exists()).toBe(false)
    expect(roomB.find('[data-testid="working-indicator"]').exists()).toBe(true)

    store.clearAll()
    await nextTick()
    expect(roomB.find('[data-testid="working-indicator"]').exists()).toBe(false)
  })
})
