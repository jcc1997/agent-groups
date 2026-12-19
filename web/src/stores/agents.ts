import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { createAgent, listAgents, normalizeAgent, startAgent, stopAgent } from '../api/agents'
import { errorMessage } from '../api/client'
import { asRecord, pick, pickString } from '../api/normalize'
import type { Agent, CreateAgentInput } from '../api/types'
import { useWorkingStore } from './working'

export const useAgentsStore = defineStore('agents', () => {
  const agents = ref<Agent[]>([])
  const loading = ref(false)
  const error = ref('')
  const loaded = ref(false)
  const creating = ref(false)
  const startingId = ref('')
  const stoppingId = ref('')

  const byId = computed(() => new Map(agents.value.map((agent) => [agent.id, agent])))
  const hasAgents = computed(() => agents.value.length > 0)

  function upsert(agent: Agent): void {
    if (!agent.id) return
    const index = agents.value.findIndex((item) => item.id === agent.id)
    if (index >= 0) {
      agents.value[index] = { ...agents.value[index], ...agent }
      return
    }
    agents.value.push(agent)
  }

  async function load(force = false): Promise<Agent[]> {
    if (loaded.value && !force) return agents.value
    loading.value = true
    error.value = ''
    try {
      const requestedAt = Date.now()
      const list = await listAgents()
      agents.value = list
      // H3: reload/reconnect restores the working pill from the hub's
      // read-only projection only (never inferred from a persisted status).
      useWorkingStore().reconcileAgents(list, requestedAt)
      loaded.value = true
      return agents.value
    } catch (cause) {
      error.value = errorMessage(cause)
      return agents.value
    } finally {
      loading.value = false
    }
  }

  async function createLeader(input: CreateAgentInput): Promise<Agent> {
    creating.value = true
    try {
      const agent = await createAgent(input)
      upsert(agent)
      loaded.value = true
      return agent
    } finally {
      creating.value = false
    }
  }

  async function start(id: string): Promise<Agent | undefined> {
    startingId.value = id
    try {
      const updated = await startAgent(id)
      if (updated) upsert(updated)
      else await load(true)
      return updated
    } finally {
      startingId.value = ''
    }
  }

  async function stop(id: string): Promise<Agent | undefined> {
    stoppingId.value = id
    try {
      const updated = await stopAgent(id)
      if (updated) upsert(updated)
      else await load(true)
      return updated
    } finally {
      stoppingId.value = ''
    }
  }

  /**
   * SSE `agent.status`: {agent, reason} or {agentId,status}. `reason` carries the
   * D2 §8.1 turn outcome (replied | no_reply | deliveredNoReply); the agent
   * payload from the hub is the base projection, so merge the outcome locally.
   */
  function applyStatusEvent(data: Record<string, unknown>): void {
    const reason = pickString(data, 'reason') ?? ''
    const outcome =
      reason === 'deliveredNoReply'
        ? 'deliveredNoReply'
        : reason === 'no_reply'
          ? 'no_reply'
          : reason === 'replied'
            ? 'replied'
            : undefined
    const candidate = pick(data, 'agent')
    if (candidate && typeof candidate === 'object') {
      const agent = normalizeAgent(candidate)
      if (!agent.id) return
      const existing = byId.value.get(agent.id)
      if (outcome && !agent.lastTurn) {
        agent.lastTurn = {
          status: outcome,
          roomId: agent.currentRoomId ?? existing?.currentRoomId,
          at: new Date().toISOString(),
        }
      }
      upsert({ ...existing, ...agent })
      return
    }
    const id = pickString(data, 'agentId', 'agent_id', 'id')
    if (!id) return
    const statusRaw = pickString(data, 'status', 'state') ?? ''
    const existing = byId.value.get(id)
    const agent = normalizeAgent({ ...asRecord(existing), id, status: statusRaw })
    upsert({
      ...existing,
      ...agent,
      id,
      status: agent.status,
      statusRaw,
      ...(outcome
        ? { lastTurn: { status: outcome, roomId: agent.currentRoomId ?? existing?.currentRoomId, at: new Date().toISOString() } }
        : {}),
    })
  }

  function reset(): void {
    agents.value = []
    loaded.value = false
    error.value = ''
  }

  return {
    agents,
    loading,
    error,
    loaded,
    creating,
    startingId,
    stoppingId,
    byId,
    hasAgents,
    load,
    createLeader,
    start,
    stop,
    upsert,
    applyStatusEvent,
    reset,
  }
})
