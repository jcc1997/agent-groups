import type { Agent } from '../api/types'
import type { ExecutionNode } from '../api/nodes'

/**
 * Team overview for the desktop status footer.
 *
 * Counts are derived from the already-loaded projections (agents store, nodes
 * store) so they stay reactive: agent.status arrives over SSE and node.health
 * patches the node status in place. No extra backend API is involved.
 *
 * Definitions match the platform status vocabulary:
 * - leader working ≈ running (`busy`); idle counts only explicitly idle leaders.
 *   Other states contribute to the total only.
 * - node online = status `online`; revoked nodes are no longer part of the
 *   team, so they are excluded from the total and everything else is offline
 *   (recently_lost / offline / unknown).
 */

export interface LeaderOverview {
  total: number
  working: number
  idle: number
}

export interface NodeOverview {
  total: number
  online: number
  offline: number
}

export interface TeamOverview {
  leaders: LeaderOverview
  nodes: NodeOverview
}

const WORKING_LEADER_STATUSES = new Set(['busy'])

export function leaderOverview(agents: Array<Pick<Agent, 'role' | 'status'>> = []): LeaderOverview {
  let total = 0
  let working = 0
  let idle = 0
  for (const agent of agents) {
    if (agent.role !== 'leader') continue
    total += 1
    if (WORKING_LEADER_STATUSES.has(agent.status)) working += 1
    if (agent.status === 'idle') idle += 1
  }
  return { total, working, idle }
}

export function nodeOverview(nodes: Array<Pick<ExecutionNode, 'status'>> = []): NodeOverview {
  let total = 0
  let online = 0
  for (const node of nodes) {
    if (node.status === 'revoked') continue
    total += 1
    if (node.status === 'online') online += 1
  }
  return { total, online, offline: total - online }
}

export function teamOverview(
  agents: Array<Pick<Agent, 'role' | 'status'>> = [],
  nodes: Array<Pick<ExecutionNode, 'status'>> = [],
): TeamOverview {
  return { leaders: leaderOverview(agents), nodes: nodeOverview(nodes) }
}
