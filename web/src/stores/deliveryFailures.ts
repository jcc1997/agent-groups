import { computed, ref } from 'vue'
import { defineStore } from 'pinia'

/**
 * Delivery failures surfaced by the SSE `delivery.failed` event (#93).
 *
 * Every failed target is recorded here, CoS included (CoS additionally keeps
 * the global error toast), so:
 *   - the room activity line shows the inline 投递失败 row (latest per agent,
 *     cleared when the agent recovers);
 *   - the message bubble can mark the failed message(s) 未送达 with the
 *     recipient state, reason and a next-step hint (#93 T2).
 *
 * The list is persisted in localStorage so a Boss/human sender still sees the
 * failure hint after a page refresh. It is bounded, cleared per agent when it
 * reports a non-error status / starts working, and cleared on reset().
 */
export interface DeliveryFailure {
  /** Delivery row id when the server sent one. */
  deliveryId?: string
  agentId: string
  agentName: string
  roomId: string
  /** Thread root of the undelivered message, when it was a thread reply. */
  threadRootId?: string
  /** First undelivered message id (single-id compatibility). */
  messageId?: string
  /** Every message id carried by the failed delivery. */
  messageIds: string[]
  error: string
  reason?: string
  failureClass?: string
  agentStatus?: string
  role?: string
  hint?: string
  at: string
}

export interface DeliveryFailureInput {
  deliveryId?: string
  agentId: string
  agentName?: string
  roomId?: string
  threadRootId?: string
  messageId?: string
  messageIds?: readonly string[]
  error: string
  reason?: string
  failureClass?: string
  agentStatus?: string
  role?: string
  hint?: string
  at?: string
}

const STORAGE_KEY = 'ag.deliveryFailures.v1'
const MAX_FAILURES = 50

function trimmed(value: string | undefined): string {
  return (value ?? '').trim()
}

function normalizedMessageIds(input: DeliveryFailureInput): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  const add = (raw: string | undefined): void => {
    const id = trimmed(raw)
    if (!id || seen.has(id)) return
    seen.add(id)
    out.push(id)
  }
  add(input.messageId)
  for (const id of input.messageIds ?? []) add(id)
  return out
}

function normalizeStoredFailure(value: unknown): DeliveryFailure | undefined {
  if (!value || typeof value !== 'object') return undefined
  const record = value as Record<string, unknown>
  const str = (key: string): string => (typeof record[key] === 'string' ? (record[key] as string).trim() : '')
  const agentId = str('agentId')
  if (!agentId) return undefined
  const messageIds = Array.isArray(record.messageIds)
    ? record.messageIds.filter((id): id is string => typeof id === 'string' && id.trim() !== '')
    : []
  return {
    deliveryId: str('deliveryId') || undefined,
    agentId,
    agentName: str('agentName') || agentId,
    roomId: str('roomId'),
    threadRootId: str('threadRootId') || undefined,
    messageId: str('messageId') || messageIds[0] || undefined,
    messageIds,
    error: typeof record.error === 'string' ? record.error : '',
    reason: str('reason') || undefined,
    failureClass: str('failureClass') || undefined,
    agentStatus: str('agentStatus') || undefined,
    role: str('role') || undefined,
    hint: str('hint') || undefined,
    at: str('at') || new Date().toISOString(),
  }
}

function loadPersisted(): Record<string, DeliveryFailure> {
  if (typeof localStorage === 'undefined') return {}
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return {}
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object') return {}
    const out: Record<string, DeliveryFailure> = {}
    for (const [key, value] of Object.entries(parsed as Record<string, unknown>)) {
      const failure = normalizeStoredFailure(value)
      if (failure) out[key] = failure
    }
    return out
  } catch {
    return {}
  }
}

function persistFailures(failures: Record<string, DeliveryFailure>): void {
  if (typeof localStorage === 'undefined') return
  try {
    if (Object.keys(failures).length === 0) localStorage.removeItem(STORAGE_KEY)
    else localStorage.setItem(STORAGE_KEY, JSON.stringify(failures))
  } catch {
    // Storage may be unavailable (private mode/quota): the in-memory state still works.
  }
}

function failureKey(failure: DeliveryFailure): string {
  if (failure.deliveryId) return `d:${failure.deliveryId}`
  return `a:${failure.agentId}:${failure.messageIds.join(',') || failure.messageId || ''}:${failure.at}`
}

function pruneFailures(failures: Record<string, DeliveryFailure>): Record<string, DeliveryFailure> {
  const entries = Object.entries(failures)
  if (entries.length <= MAX_FAILURES) return failures
  entries.sort((a, b) => (a[1].at || '').localeCompare(b[1].at || ''))
  return Object.fromEntries(entries.slice(entries.length - MAX_FAILURES))
}

export const useDeliveryFailuresStore = defineStore('deliveryFailures', () => {
  const failures = ref<Record<string, DeliveryFailure>>(loadPersisted())

  /** Latest failure per recipient agent id (activity line + backwards compat). */
  const byAgent = computed<Record<string, DeliveryFailure>>(() => {
    const latest: Record<string, DeliveryFailure> = {}
    for (const failure of Object.values(failures.value)) {
      const current = latest[failure.agentId]
      if (!current || (failure.at || '') >= (current.at || '')) latest[failure.agentId] = failure
    }
    return latest
  })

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
    const agentId = trimmed(input.agentId)
    if (!agentId) return undefined
    const messageIds = normalizedMessageIds(input)
    const failure: DeliveryFailure = {
      deliveryId: trimmed(input.deliveryId) || undefined,
      agentId,
      agentName: trimmed(input.agentName) || agentId,
      roomId: trimmed(input.roomId),
      threadRootId: trimmed(input.threadRootId) || undefined,
      messageId: messageIds[0] || trimmed(input.messageId) || undefined,
      messageIds,
      error: input.error,
      reason: trimmed(input.reason) || undefined,
      failureClass: trimmed(input.failureClass) || undefined,
      agentStatus: trimmed(input.agentStatus) || undefined,
      role: trimmed(input.role) || undefined,
      hint: trimmed(input.hint) || undefined,
      at: input.at ?? new Date().toISOString(),
    }
    const next = pruneFailures({ ...failures.value, [failureKey(failure)]: failure })
    failures.value = next
    persistFailures(next)
    return failure
  }

  /** Drop every failure for the agent (it recovered or started working again). */
  function clearAgent(agentId: string): void {
    if (!agentId) return
    const next: Record<string, DeliveryFailure> = {}
    let changed = false
    for (const [key, failure] of Object.entries(failures.value)) {
      if (failure.agentId === agentId) {
        changed = true
        continue
      }
      next[key] = failure
    }
    if (!changed) return
    failures.value = next
    persistFailures(next)
  }

  function failureOf(agentId: string): DeliveryFailure | undefined {
    return agentId ? byAgent.value[agentId] : undefined
  }

  function failuresInRoom(roomId: string): DeliveryFailure[] {
    return roomId ? (byRoom.value[roomId] ?? []) : []
  }

  /** Failures whose delivery carried this message id (message bubble marker). */
  function failuresForMessage(messageId: string): DeliveryFailure[] {
    const id = trimmed(messageId)
    if (!id) return []
    return Object.values(failures.value)
      .filter((failure) => failure.messageId === id || failure.messageIds.includes(id))
      .sort((a, b) => (a.at || '').localeCompare(b.at || ''))
  }

  function clear(): void {
    failures.value = {}
    persistFailures({})
  }

  return {
    failures,
    byAgent,
    byRoom,
    record,
    clearAgent,
    failureOf,
    failuresInRoom,
    failuresForMessage,
    clear,
  }
})
