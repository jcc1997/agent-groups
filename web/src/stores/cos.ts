import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import {
  createCoS as apiCreateCoS,
  getCoS,
} from '../api/cos'
import {
  patchAgentConfigResult,
  restartAgent as apiRestartAgent,
  resetAgentSession as apiResetAgentSession,
  startAgent,
  stopAgent,
} from '../api/agents'
import { errorMessage } from '../api/client'
import type {
  CreateCoSInput,
  CreateCoSResult,
  CoSInfo,
} from '../api/types'
import { useWorkingStore } from './working'

/**
 * M7 global singleton CoS store.
 * - `load()` → null when the hub answers 404 COS_NOT_CREATED;
 * - create/save/restart/reset-session all go through the real APIs;
 * - never stores the raw agent token returned once by POST /cos.
 */
export const useCoSStore = defineStore('cos', () => {
  const info = ref<CoSInfo | null>(null)
  const loading = ref(false)
  const loaded = ref(false)
  const error = ref('')
  const notCreated = ref(false)
  const creating = ref(false)
  const saving = ref(false)
  const restarting = ref(false)
  const resetting = ref(false)
  const starting = ref(false)

  const agent = computed(() => info.value?.agent ?? null)
  const id = computed(() => info.value?.agent?.id ?? '')
  const name = computed(() => info.value?.agent?.name ?? '')
  const runtime = computed(() => info.value?.agent?.runtime ?? '')
  const model = computed(() => info.value?.agent?.model ?? '')
  const provider = computed(() => info.value?.agent?.provider ?? info.value?.effectiveConfig?.provider ?? '')
  const prompt = computed(() => info.value?.prompt ?? '')
  const skills = computed(() => info.value?.skills ?? [])
  const status = computed(() => info.value?.agent?.status ?? 'unknown')
  const roomId = computed(() => info.value?.roomId ?? info.value?.currentRoomId ?? '')
  const currentRoom = computed(() => info.value?.currentRoom)
  const unreadCount = computed(() => info.value?.unreadCount ?? 0)

  let activeLoad: Promise<CoSInfo | null> | null = null

  async function runLoad(): Promise<CoSInfo | null> {
    loading.value = true
    error.value = ''
    try {
      const requestedAt = Date.now()
      const next = await getCoS()
      info.value = next
      notCreated.value = next === null
      loaded.value = true
      useWorkingStore().reconcileCoS(next?.agent ?? null, requestedAt)
      return next
    } catch (cause) {
      error.value = errorMessage(cause)
      return info.value
    } finally {
      loading.value = false
    }
  }

  async function load(force = false): Promise<CoSInfo | null> {
    if (loaded.value && !force && info.value) return info.value
    if (activeLoad) return activeLoad
    const pending = runLoad().finally(() => {
      if (activeLoad === pending) activeLoad = null
    })
    activeLoad = pending
    return pending
  }

  async function create(input: CreateCoSInput): Promise<{ result?: CreateCoSResult; error?: string }> {
    creating.value = true
    error.value = ''
    try {
      const result = await apiCreateCoS(input)
      await load(true)
      return { result }
    } catch (cause) {
      error.value = errorMessage(cause)
      return { error: errorMessage(cause) }
    } finally {
      creating.value = false
    }
  }

  /** POST /agents/{id}/start after create (onboarding 06: creation and start are separate). */
  async function start(): Promise<{ error?: string }> {
    if (!id.value) return { error: '尚未创建 CoS。' }
    starting.value = true
    try {
      await startAgent(id.value)
      await load(true)
      return {}
    } catch (cause) {
      return { error: errorMessage(cause) }
    } finally {
      starting.value = false
    }
  }

  async function save(patch: Record<string, unknown>): Promise<{ error?: string; warning?: string }> {
    if (!id.value) return { error: '尚未创建 CoS。' }
    saving.value = true
    try {
      const result = await patchAgentConfigResult(id.value, patch)
      await load(true)
      return result.warning ? { warning: result.warning } : {}
    } catch (cause) {
      return { error: errorMessage(cause) }
    } finally {
      saving.value = false
    }
  }

  async function stop(): Promise<{ error?: string }> {
    if (!id.value) return { error: '尚未创建 CoS。' }
    try {
      await stopAgent(id.value)
      await load(true)
      return {}
    } catch (cause) {
      return { error: errorMessage(cause) }
    }
  }

  async function restart(): Promise<{ error?: string }> {
    if (!id.value) return { error: '尚未创建 CoS。' }
    restarting.value = true
    try {
      const updated = await apiRestartAgent(id.value)
      if (updated) {
        applyAgentPatch(updated)
      } else {
        // Immediate recovered projection when the hub returns no agent body;
        // the following refresh corrects it with the authoritative info.
        applyAgentPatch({
          status: 'idle',
          statusRaw: 'idle',
          lastError: undefined,
          lastErrorKind: undefined,
          lastErrorCode: undefined,
          lastErrorAt: undefined,
        })
      }
      await load(true)
      return {}
    } catch (cause) {
      return { error: errorMessage(cause) }
    } finally {
      restarting.value = false
    }
  }

  async function resetSession(): Promise<{ error?: string }> {
    if (!id.value) return { error: '尚未创建 CoS。' }
    resetting.value = true
    try {
      await apiResetAgentSession(id.value)
      await load(true)
      return {}
    } catch (cause) {
      return { error: errorMessage(cause) }
    } finally {
      resetting.value = false
    }
  }

  /** Patch local projection (e.g. SSE agent.status) without a refetch. */
  function applyAgentPatch(patch: Partial<CoSInfo['agent']>): void {
    if (!info.value) return
    info.value = { ...info.value, agent: { ...info.value.agent, ...patch } }
  }

  function setUnreadCount(count: number): void {
    if (!info.value) return
    info.value = { ...info.value, unreadCount: Math.max(0, count) }
  }

  function reset(): void {
    info.value = null
    loaded.value = false
    notCreated.value = false
    error.value = ''
  }

  return {
    info,
    loading,
    loaded,
    error,
    notCreated,
    creating,
    saving,
    restarting,
    resetting,
    starting,
    agent,
    id,
    name,
    runtime,
    model,
    provider,
    prompt,
    skills,
    status,
    roomId,
    currentRoom,
    unreadCount,
    load,
    create,
    start,
    stop,
    save,
    restart,
    resetSession,
    applyAgentPatch,
    setUnreadCount,
    reset,
  }
})
