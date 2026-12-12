import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import {
  createWorker,
  getWorkerDetail,
  listWorkers,
  startWorker,
  stopWorker,
  teamErrorText,
  updateWorkerConfig,
  workersFromAgents,
  type WorkerInput,
} from '../api/team'
import type { Agent } from '../api/types'
import type { AgentConfigPatchResult } from '../api/agents'
import { useAgentsStore } from './agents'

/**
 * Team (niuma) store — boss side (lead ruling 2026-12-10).
 *
 * Workers come from the generic agents API (`leaderId` + `role` filters). Detail
 * fields (effective config / workspace / currentRoomId / lastTurn) require one
 * `GET /agents/{id}` per worker; we load them lazily and merge into the agents
 * store so XSS-safe read-only views can show workspace/worktree.
 */
export const useTeamStore = defineStore('team', () => {
  const agents = useAgentsStore()

  const loadingByLeader = ref<Record<string, boolean>>({})
  const errorByLeader = ref<Record<string, string>>({})
  const detailLoaded = ref<Record<string, boolean>>({})
  const detailLoading = ref<Record<string, boolean>>({})
  const creating = ref(false)
  const createError = ref('')
  const actingId = ref('')
  const savingId = ref('')
  const actionError = ref('')
  /** Last worker-config result, used to surface 已热更 / 下一次启动生效. */
  const lastPatch = ref<{ agentId: string; hotReloaded: boolean; warning?: string } | null>(null)

  const workersOf = computed(() => (leaderId: string | undefined): Agent[] => {
    if (!leaderId) return []
    return workersFromAgents(agents.agents, leaderId)
  })

  function workersFor(leaderId: string | undefined): Agent[] {
    return workersOf.value(leaderId)
  }

  function countFor(leaderId: string | undefined): number {
    return workersFor(leaderId).length
  }

  async function load(leaderId: string, force = false): Promise<Agent[]> {
    loadingByLeader.value[leaderId] = true
    errorByLeader.value[leaderId] = ''
    actionError.value = ''
    try {
      const list = await listWorkers(leaderId)
      for (const worker of list) agents.upsert({ ...worker, leaderId: worker.leaderId ?? leaderId })
      return workersFor(leaderId)
    } catch (cause) {
      errorByLeader.value[leaderId] = teamErrorText(cause)
      if (!agents.loaded) await agents.load(force)
      return workersFor(leaderId)
    } finally {
      loadingByLeader.value[leaderId] = false
    }
  }

  /** Merge effective detail (config/workspace/currentRoomId/lastTurn) into agents. */
  async function loadDetails(leaderId: string, force = false): Promise<void> {
    const workers = workersFor(leaderId)
    await Promise.all(
      workers.map(async (worker) => {
        if (!force && detailLoaded.value[worker.id]) return
        detailLoading.value[worker.id] = true
        try {
          const detail = await getWorkerDetail(worker.id)
          const effective = detail.effectiveConfig ?? detail.agent.effectiveConfig
          agents.upsert({
            ...detail.agent,
            leaderId: detail.agent.leaderId ?? leaderId,
            roleTemplate:
              detail.agent.roleTemplate ??
              effective?.roleTemplate ??
              (typeof detail.config.roleTemplate === 'string' ? detail.config.roleTemplate : undefined),
            effectiveConfig: effective,
            inherited: detail.inherited ?? detail.agent.inherited,
            currentRoomId: detail.currentRoomId ?? detail.agent.currentRoomId,
            activeRoomId: detail.activeRoomId ?? detail.agent.activeRoomId,
            workspace: detail.workspace ?? detail.agent.workspace,
            worktree: detail.worktree ?? detail.agent.worktree,
            branch: detail.branch ?? detail.agent.branch,
          } as Agent)
          detailLoaded.value[worker.id] = true
        } catch {
          // Detail is best-effort; the row still renders from the list projection.
        } finally {
          detailLoading.value[worker.id] = false
        }
      }),
    )
  }

  async function create(leaderId: string, input: WorkerInput): Promise<Agent | undefined> {
    creating.value = true
    createError.value = ''
    try {
      const agent = await createWorker(leaderId, input)
      if (!agent.role || agent.role !== 'niuma') {
        // Rollout guard: older hubs ignore role/leaderId on POST /agents and
        // would create another leader. Report instead of polluting the list.
        createError.value = 'hub 尚未支持创建 niuma（task-13 落地中）；niuma 创建接口就绪后这里会自动可用。'
        return undefined
      }
      if (agent.id) {
        agents.upsert({ ...agent, leaderId: agent.leaderId ?? leaderId, role: 'niuma' })
        // Fetch detail once to hydrate effectiveConfig/inherited/currentRoomId.
        try {
          const detail = await getWorkerDetail(agent.id)
          agents.upsert({
            ...detail.agent,
            leaderId: detail.agent.leaderId ?? leaderId,
            effectiveConfig: detail.effectiveConfig ?? detail.agent.effectiveConfig,
            inherited: detail.inherited ?? detail.agent.inherited,
            currentRoomId: detail.currentRoomId ?? detail.agent.currentRoomId,
          } as Agent)
          detailLoaded.value[agent.id] = true
        } catch {
          // best-effort hydration
        }
      }
      return agent
    } catch (cause) {
      createError.value = teamErrorText(cause)
      return undefined
    } finally {
      creating.value = false
    }
  }

  async function start(id: string): Promise<Agent | undefined> {
    actingId.value = id
    actionError.value = ''
    try {
      const agent = await startWorker(id)
      if (agent) agents.upsert(agent)
      return agent
    } catch (cause) {
      actionError.value = teamErrorText(cause)
      return undefined
    } finally {
      actingId.value = ''
    }
  }

  async function stop(id: string): Promise<Agent | undefined> {
    actingId.value = id
    actionError.value = ''
    try {
      const agent = await stopWorker(id)
      if (agent) agents.upsert(agent)
      return agent
    } catch (cause) {
      actionError.value = teamErrorText(cause)
      return undefined
    } finally {
      actingId.value = ''
    }
  }

  async function configure(
    id: string,
    patch: Record<string, unknown>,
  ): Promise<AgentConfigPatchResult | undefined> {
    savingId.value = id
    actionError.value = ''
    try {
      const result = await updateWorkerConfig(id, patch)
      if (result.agent) {
        agents.upsert({
          ...result.agent,
          effectiveConfig: result.effectiveConfig ?? result.agent.effectiveConfig,
          inherited: result.inherited ?? result.agent.inherited,
        })
      }
      lastPatch.value = {
        agentId: id,
        hotReloaded: result.hotReloaded === true,
        warning: result.warning,
      }
      return result
    } catch (cause) {
      actionError.value = teamErrorText(cause)
      return undefined
    } finally {
      savingId.value = ''
    }
  }

  function reset(): void {
    loadingByLeader.value = {}
    errorByLeader.value = {}
    detailLoaded.value = {}
    actionError.value = ''
    createError.value = ''
  }

  return {
    loadingByLeader,
    errorByLeader,
    detailLoaded,
    detailLoading,
    creating,
    createError,
    actingId,
    savingId,
    actionError,
    lastPatch,
    workersFor,
    countFor,
    load,
    loadDetails,
    create,
    start,
    stop,
    configure,
    reset,
  }
})
