import type { Agent } from '../api/types'
import type { ExecutionNode } from '../api/nodes'
import { computeAgentOffline } from './cosStatus'
import { routePath } from './routeTable'

/**
 * Pure selector behind the sidebar "N 个 Agent 工作中" pill (issue #21).
 *
 * Input is the working store's `byAgent` entries plus the loaded agents/nodes
 * projections and the CoS id. CoS (by role or id) and Boss are never counted;
 * errored/stopped/archived and offline agents are dropped even if a stale
 * working entry still exists.
 */
export interface WorkingAgentEntry {
  agentId: string
  agentName: string
  role: string
  roomId: string
  since?: string
  reason?: string
}

export interface WorkingAgentItem extends WorkingAgentEntry {
  /**
   * Room route for the agent's current site; `null` when the entry carries no
   * room id (the list still shows the agent, but it cannot be clicked).
   */
  path: string | null
}

export interface WorkingAgentsSelection {
  items: WorkingAgentItem[]
  count: number
}

export interface SelectWorkingAgentsInput {
  entries:
    | readonly WorkingAgentEntry[]
    | Record<string, WorkingAgentEntry>
    | null
    | undefined
  agents?:
    | ReadonlyMap<string, Agent>
    | readonly Agent[]
    | Record<string, Agent>
    | null
  nodes?: readonly ExecutionNode[] | null
  cosId?: string
  now?: number
}

const EXCLUDED_ROLES = new Set(['cos', 'boss'])
const EXCLUDED_STATUSES = new Set(['error', 'stopped', 'archived'])

function toAgentMap(
  agents: SelectWorkingAgentsInput['agents'],
): Map<string, Agent> {
  if (!agents) return new Map()
  if (agents instanceof Map) return new Map(agents)
  if (Array.isArray(agents)) {
    return new Map((agents as readonly Agent[]).filter((agent) => agent?.id).map((agent) => [agent.id, agent]))
  }
  const record = agents as Record<string, Agent>
  const map = new Map<string, Agent>()
  for (const [id, agent] of Object.entries(record)) {
    if (agent?.id) map.set(agent.id, agent)
    else if (agent) map.set(id, { ...agent, id })
  }
  return map
}

function toEntries(
  entries: SelectWorkingAgentsInput['entries'],
): WorkingAgentEntry[] {
  if (!entries) return []
  if (Array.isArray(entries)) return [...(entries as readonly WorkingAgentEntry[])]
  return Object.values(entries as Record<string, WorkingAgentEntry>)
}

function agentStatuses(agent: Agent): string[] {
  return [agent.status, agent.statusRaw]
    .filter((value): value is string => typeof value === 'string')
    .map((value) => value.trim().toLowerCase())
}

/** Route to an agent's current site room; `null` when roomId is empty. */
export function workingAgentPath(
  entry: Pick<WorkingAgentEntry, 'roomId' | 'agentId'>,
): string | null {
  const roomId = (entry.roomId ?? '').trim()
  if (!roomId) return null
  return routePath({ name: 'leader', leaderId: roomId, room: 'direct' })
}

/**
 * Working, non-CoS agents with live agents/nodes state applied, in a stable
 * order (agentName, then agentId). Unknown agents (no row in `agents.byId`
 * yet) are kept: the working projection is the trigger, status is a filter.
 */
export function selectWorkingAgents(
  input: SelectWorkingAgentsInput,
): WorkingAgentsSelection {
  const byId = toAgentMap(input.agents)
  const nodes = input.nodes ?? []
  const now = input.now ?? Date.now()
  const cosId = (input.cosId ?? '').trim()
  const items: WorkingAgentItem[] = []

  for (const entry of toEntries(input.entries)) {
    if (!entry || !entry.agentId) continue
    if (cosId && entry.agentId === cosId) continue
    const agent = byId.get(entry.agentId)
    const role = (entry.role || agent?.role || '').trim().toLowerCase()
    if (EXCLUDED_ROLES.has(role)) continue
    if (agent) {
      const statuses = agentStatuses(agent)
      if (statuses.some((status) => EXCLUDED_STATUSES.has(status))) continue
      if (computeAgentOffline(agent, nodes, now).offline) continue
    }
    items.push({
      agentId: entry.agentId,
      agentName: entry.agentName || agent?.name || entry.agentId,
      role,
      roomId: entry.roomId ?? '',
      since: entry.since,
      reason: entry.reason,
      path: workingAgentPath(entry),
    })
  }

  items.sort(
    (a, b) =>
      a.agentName.localeCompare(b.agentName) ||
      a.agentId.localeCompare(b.agentId),
  )
  return { items, count: items.length }
}
