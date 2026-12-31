import { computed, ref } from 'vue'
import { defineStore } from 'pinia'

/**
 * Session-scoped record of non-CoS delivery failures surfaced by the SSE
 * `delivery.failed` event. CoS failures keep the global error toast; every
 * other target (Leader/Niuma) is recorded here so the room activity line can
 * show it inline instead of popping a toast. State is in-memory only and
 * clears on the next successful turn/status for that agent (or on reset).
 */
export interface DeliveryFailure {
  agentId: string
  agentName: string
  roomId: string
  error: string
  at: string
}

export interface DeliveryFailureInput {
  agentId: string
  agentName?: string
  roomId?: string
  error: string
  at?: string
}

export const useDeliveryFailuresStore = defineStore('deliveryFailures', () => {
  /** Latest failure per recipient agent id. */
  const byAgent = ref<Record<string, DeliveryFailure>>({})

  /** Same failures grouped by the room the failed delivery targeted. */
  const byRoom = computed<Record<string, DeliveryFailure[]>>(() => {
    const grouped: Record<string, DeliveryFailure[]> = {}
    for (const failure of Object.values(byAgent.value)) {
      if (!failure.roomId) continue
      const list = grouped[failure.roomId] ?? (grouped[failure.roomId] = [])
      list.push(failure)
    }
    return grouped
  })

  function record(input: DeliveryFailureInput): DeliveryFailure | undefined {
    const agentId = (input.agentId ?? '').trim()
    if (!agentId) return undefined
    const failure: DeliveryFailure = {
      agentId,
      agentName: (input.agentName ?? '').trim() || agentId,
      roomId: (input.roomId ?? '').trim(),
      error: input.error,
      at: input.at ?? new Date().toISOString(),
    }
    byAgent.value = { ...byAgent.value, [agentId]: failure }
    return failure
  }

  /** Drop the failure once the agent is working or reports a non-error status. */
  function clearAgent(agentId: string): void {
    if (!agentId || !(agentId in byAgent.value)) return
    const next = { ...byAgent.value }
    delete next[agentId]
    byAgent.value = next
  }

  function failureOf(agentId: string): DeliveryFailure | undefined {
    return agentId ? byAgent.value[agentId] : undefined
  }

  function failuresInRoom(roomId: string): DeliveryFailure[] {
    return roomId ? (byRoom.value[roomId] ?? []) : []
  }

  function clear(): void {
    byAgent.value = {}
  }

  return {
    byAgent,
    byRoom,
    record,
    clearAgent,
    failureOf,
    failuresInRoom,
    clear,
  }
})
