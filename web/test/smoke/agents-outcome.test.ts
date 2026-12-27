import { describe, expect, it } from 'vitest'
import { normalizeAgent } from '../../src/api/agents'
import { displayStatus } from '../../src/lib/agent'
import { useAgentsStore } from '../../src/stores/agents'

function makeAgentRecord(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    id: 'niuma-1',
    name: '阿牛',
    role: 'niuma',
    status: 'idle',
    ...overrides,
  }
}

describe('agent turn outcomes (no_reply vs deliveredNoReply)', () => {
  it('keeps no_reply distinct from unreplied in displayStatus', () => {
    expect(displayStatus(normalizeAgent(makeAgentRecord({ lastTurn: { status: 'no_reply' } })))).toBe('idle')
    expect(displayStatus(normalizeAgent(makeAgentRecord({ lastTurn: { status: 'no-reply' } })))).toBe('idle')
    expect(displayStatus(normalizeAgent(makeAgentRecord({ lastTurn: { status: 'replied' } })))).toBe('idle')
    expect(displayStatus(normalizeAgent(makeAgentRecord({ lastTurn: { status: 'deliveredNoReply' } })))).toBe(
      'unreplied',
    )
    expect(
      displayStatus(normalizeAgent(makeAgentRecord({ lastTurn: { status: 'delivered_no_reply' } }))),
    ).toBe('unreplied')
  })

  it('does not normalize a no_reply raw status to unreplied', () => {
    expect(normalizeAgent(makeAgentRecord({ status: 'no_reply' })).status).not.toBe('unreplied')
    expect(normalizeAgent(makeAgentRecord({ status: 'unreplied' })).status).toBe('unreplied')
    expect(normalizeAgent(makeAgentRecord({ status: 'delivered_no_reply' })).status).toBe('unreplied')
  })

  it('stores the no_reply SSE outcome without marking the agent unreplied', () => {
    const store = useAgentsStore()
    store.reset()
    store.applyStatusEvent({
      agent: makeAgentRecord({ id: 'niuma-1', status: 'idle', statusRaw: 'idle' }),
      reason: 'no_reply',
    })
    const agent = store.byId.get('niuma-1')!
    expect(agent.lastTurn?.status).toBe('no_reply')
    expect(agent.status).toBe('idle')
    expect(displayStatus(agent)).toBe('idle')
  })

  it('stores the deliveredNoReply SSE outcome as unreplied', () => {
    const store = useAgentsStore()
    store.reset()
    store.applyStatusEvent({
      agent: makeAgentRecord({ id: 'niuma-1', status: 'idle', statusRaw: 'idle' }),
      reason: 'deliveredNoReply',
    })
    const agent = store.byId.get('niuma-1')!
    expect(agent.lastTurn?.status).toBe('deliveredNoReply')
    expect(displayStatus(agent)).toBe('unreplied')
  })

  it('handles the id-only SSE shape for both outcomes', () => {
    const store = useAgentsStore()
    store.reset()
    store.upsert(normalizeAgent(makeAgentRecord({ id: 'niuma-1' })))
    store.applyStatusEvent({ agentId: 'niuma-1', status: 'idle', reason: 'no_reply' })
    expect(store.byId.get('niuma-1')?.lastTurn?.status).toBe('no_reply')
    expect(store.byId.get('niuma-1')?.status).toBe('idle')

    store.applyStatusEvent({ agentId: 'niuma-1', status: 'idle', reason: 'deliveredNoReply' })
    expect(store.byId.get('niuma-1')?.lastTurn?.status).toBe('deliveredNoReply')
    expect(displayStatus(store.byId.get('niuma-1')!)).toBe('unreplied')
  })
})
