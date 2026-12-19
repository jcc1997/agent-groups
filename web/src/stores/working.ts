import { ref } from 'vue'
import { defineStore } from 'pinia'
import { asRecord, pick, pickString } from '../api/normalize'
import type { Agent } from '../api/types'

/**
 * H3 working/thinking indicator state (ephemeral; never a chat message).
 *
 * Source of truth is the hub's read-only `working` projection + the
 * `agent.working` SSE event `{agentId, agentName, role, roomId, working,
 * reason, at, since?}`. The store only holds ids/names/rooms for the pill; it
 * never touches messages/DB. Reload reconciles from GET /agents (and
 * /secretary) `working`/`currentRoomId`, so a still-running turn reappears and
 * a cleared/errored/disconnected one never resurrects from an old status row.
 */
export interface WorkingAgent {
  agentId: string
  agentName: string
  role: string
  roomId: string
  since?: string
  reason?: string
}

type WorkingReconcileAgent = Pick<
  Agent,
  'id' | 'name' | 'role' | 'status' | 'currentRoomId' | 'working' | 'workingRoomId' | 'workingSince'
>

export const useWorkingStore = defineStore('working', () => {
  const byAgent = ref<Record<string, WorkingAgent>>({})
  // Client receive time of the last live signal per agent. Reconcile skips an
  // agent whose live signal arrived at/after the REST request started, so an
  // older snapshot can never overwrite a newer start/clear (reload race).
  const lastEventAt: Record<string, number> = {}

  function touch(agentId: string, at = Date.now()): void {
    lastEventAt[agentId] = at
  }

  function drop(agentId: string): void {
    if (!(agentId in byAgent.value)) return
    const next = { ...byAgent.value }
    delete next[agentId]
    byAgent.value = next
  }

  function set(agentId: string, entry: WorkingAgent): void {
    const existing = byAgent.value[agentId]
    if (
      existing &&
      existing.roomId === entry.roomId &&
      existing.agentName === entry.agentName &&
      existing.role === entry.role
    ) {
      return
    }
    byAgent.value = { ...byAgent.value, [agentId]: entry }
  }

  /** Apply one SSE `agent.working` payload. */
  function applyEvent(raw: Record<string, unknown>): void {
    const agentId = pickString(raw, 'agentId', 'agent_id', 'id')
    if (!agentId) return
    const working =
      typeof raw.working === 'boolean'
        ? raw.working
        : pickString(raw, 'state', 'status') === 'working'
    if (typeof working !== 'boolean') return
    touch(agentId)
    if (!working) {
      drop(agentId)
      return
    }
    const roomId = pickString(raw, 'roomId', 'room_id', 'currentRoomId')
    if (!roomId) return
    const existing = byAgent.value[agentId]
    set(agentId, {
      agentId,
      roomId,
      agentName: pickString(raw, 'agentName', 'name') ?? existing?.agentName ?? agentId,
      role: pickString(raw, 'role') ?? existing?.role ?? '',
      since: pickString(raw, 'since', 'startedAt') ?? existing?.since,
      reason: pickString(raw, 'reason'),
    })
  }

  /** Clear one agent's indicator (e.g. non-running `agent.status` fallback). */
  function clearAgent(agentId: string, at = Date.now()): void {
    if (!agentId) return
    touch(agentId, at)
    drop(agentId)
  }

  /** Clear everything when the SSE connection drops / on logout: no stale pill. */
  function clearAll(): void {
    const now = Date.now()
    for (const agentId of Object.keys(byAgent.value)) lastEventAt[agentId] = now
    byAgent.value = {}
  }

  /** A working agent's site change moves the indicator (no new agent entry). */
  function applySiteChange(agentId: string, currentRoomId: string | undefined): void {
    if (!agentId || !currentRoomId) return
    const existing = byAgent.value[agentId]
    if (!existing || existing.roomId === currentRoomId) return
    touch(agentId)
    set(agentId, { ...existing, roomId: currentRoomId })
  }

  /**
   * Reconcile the read-only projection from GET /agents. Only agents the hub
   * explicitly marks `working` are shown (never inferred from persisted
   * status); stale non-secretary entries for agents no longer listed clear.
   */
  function reconcileAgents(list: WorkingReconcileAgent[], requestedAt = Date.now()): void {
    const next: Record<string, WorkingAgent> = { ...byAgent.value }
    const present = new Set<string>()
    for (const agent of list ?? []) {
      if (!agent?.id) continue
      present.add(agent.id)
      if (lastEventAt[agent.id] !== undefined && lastEventAt[agent.id] >= requestedAt) continue
      if (agent.working === true) {
        // Current site is authoritative for placement; workingRoomId is only a
        // fallback if a mid-move snapshot omitted currentRoomId.
        const roomId = agent.currentRoomId || agent.workingRoomId
        if (!roomId) {
          delete next[agent.id]
          continue
        }
        const existing = next[agent.id]
        next[agent.id] = {
          agentId: agent.id,
          roomId,
          agentName: agent.name ?? existing?.agentName ?? agent.id,
          role: agent.role ?? existing?.role ?? '',
          since: agent.workingSince ?? existing?.since,
        }
      } else {
        delete next[agent.id]
      }
    }
    // The agents list is authoritative for non-secretary agents; the
    // secretary is not in GET /agents and is reconciled from /secretary.
    for (const [id, entry] of Object.entries(next)) {
      if (present.has(id) || entry.role === 'secretary') continue
      delete next[id]
    }
    byAgent.value = next
  }

  /** Reconcile the singleton secretary from GET /secretary (agent payload). */
  function reconcileSecretary(agent: WorkingReconcileAgent | null | undefined, requestedAt = Date.now()): void {
    const agentId = agent?.id
    if (!agentId) {
      // Secretary not created/loaded: drop stale secretary entries (never a
      // live event newer than the request).
      const next = { ...byAgent.value }
      for (const [id, entry] of Object.entries(next)) {
        if (entry.role !== 'secretary') continue
        if (lastEventAt[id] !== undefined && lastEventAt[id] >= requestedAt) continue
        delete next[id]
      }
      byAgent.value = next
      return
    }
    if (lastEventAt[agentId] !== undefined && lastEventAt[agentId] >= requestedAt) return
    if (agent.working === true) {
      const roomId = agent.currentRoomId || agent.workingRoomId
      if (!roomId) {
        drop(agentId)
        return
      }
      set(agentId, {
        agentId,
        roomId,
        agentName: agent.name ?? 'Secretary',
        role: agent.role ?? 'secretary',
        since: agent.workingSince,
      })
      return
    }
    drop(agentId)
  }

  /** Working agents currently at the given room (empty when room id is empty). */
  function agentsInRoom(roomId: string | undefined): WorkingAgent[] {
    if (!roomId) return []
    return Object.values(byAgent.value).filter((entry) => entry.roomId === roomId)
  }

  /** SSE `agent.working` handler used by the events store (pick nested data if any). */
  function handleSseData(raw: unknown): void {
    const record = asRecord(raw)
    const inner = pick(record, 'data')
    applyEvent(inner && typeof inner === 'object' ? asRecord(inner) : record)
  }

  function reset(): void {
    byAgent.value = {}
    for (const key of Object.keys(lastEventAt)) delete lastEventAt[key]
  }

  function isWorking(agentId: string): boolean {
    return Boolean(agentId && byAgent.value[agentId])
  }

  return {
    byAgent,
    applyEvent,
    handleSseData,
    clearAgent,
    clearAll,
    applySiteChange,
    reconcileAgents,
    reconcileSecretary,
    agentsInRoom,
    isWorking,
    reset,
  }
})
