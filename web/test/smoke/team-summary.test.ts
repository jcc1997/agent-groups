import { describe, expect, it } from 'vitest'
import type { Agent } from '../../src/api/types'
import type { ExecutionNode } from '../../src/api/nodes'
import { leaderOverview, nodeOverview, teamOverview } from '../../src/lib/teamSummary'

function agent(overrides: Partial<Agent> = {}): Agent {
  return {
    id: 'a1',
    name: 'Agent',
    role: 'leader',
    runtime: 'fake',
    status: 'idle',
    statusRaw: 'idle',
    ...overrides,
  }
}

function node(overrides: Partial<ExecutionNode> = {}): ExecutionNode {
  return {
    id: 'n1',
    name: 'Node',
    status: 'online',
    version: '1.0.0',
    platform: 'linux',
    arch: 'amd64',
    compatible: true,
    compatRange: '',
    updateAvailable: false,
    latestVersion: '',
    runtimes: [],
    ...overrides,
  }
}

describe('leader overview', () => {
  it('counts only leaders and splits working / idle', () => {
    const view = leaderOverview([
      agent({ id: 'l1', role: 'leader', status: 'busy' }),
      agent({ id: 'l2', role: 'leader', status: 'idle' }),
      agent({ id: 'l3', role: 'leader', status: 'stopped' }),
      // Non-leaders never make the team overview.
      agent({ id: 'n1', role: 'niuma', status: 'busy' }),
      agent({ id: 's1', role: 'secretary', status: 'busy' }),
    ])
    expect(view).toEqual({ total: 3, working: 1, idle: 1 })
  })

  it('is empty-safe and excludes unknown statuses from idle without crashing', () => {
    expect(leaderOverview([])).toEqual({ total: 0, working: 0, idle: 0 })
    expect(leaderOverview([agent({ status: 'mystery-state' as Agent['status'] })])).toEqual({
      total: 1,
      working: 0,
      idle: 0,
    })
  })
})

describe('node overview', () => {
  it('counts active nodes and splits online / offline', () => {
    const view = nodeOverview([
      node({ id: 'n1', status: 'online' }),
      node({ id: 'n2', status: 'recently_lost' }),
      node({ id: 'n3', status: 'offline' }),
      // Revoked nodes are gone from the team view.
      node({ id: 'n4', status: 'revoked' }),
    ])
    expect(view).toEqual({ total: 3, online: 1, offline: 2 })
  })

  it('is empty-safe and treats unknown statuses as offline', () => {
    expect(nodeOverview([])).toEqual({ total: 0, online: 0, offline: 0 })
    expect(nodeOverview([node({ status: 'mystery' as ExecutionNode['status'] })])).toEqual({
      total: 1,
      online: 0,
      offline: 1,
    })
  })
})

describe('team overview', () => {
  it('combines leaders and nodes', () => {
    expect(
      teamOverview(
        [agent({ status: 'busy' }), agent({ id: 'l2', status: 'idle' })],
        [node({ status: 'online' }), node({ id: 'n2', status: 'offline' })],
      ),
    ).toEqual({
      leaders: { total: 2, working: 1, idle: 1 },
      nodes: { total: 2, online: 1, offline: 1 },
    })
  })
})
