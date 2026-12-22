import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { listNodes, type ExecutionNode, type NodeStatus } from '../api/nodes'
import { errorMessage } from '../api/client'
import { asRecord, pickString } from '../api/normalize'

/**
 * Execution-node projection shared by the desktop status footer (leader/node
 * overview) and settings. Loaded once at boot and patched from the `node.health`
 * SSE event; a refetch stays available for explicit refresh.
 */
export const useNodesStore = defineStore('nodes', () => {
  const nodes = ref<ExecutionNode[]>([])
  const loading = ref(false)
  const error = ref('')
  const loaded = ref(false)

  const byId = computed(() => new Map(nodes.value.map((node) => [node.id, node])))
  const activeNodes = computed(() => nodes.value.filter((node) => node.status !== 'revoked'))

  async function load(force = false): Promise<ExecutionNode[]> {
    if (loaded.value && !force) return nodes.value
    loading.value = true
    error.value = ''
    try {
      nodes.value = await listNodes()
      loaded.value = true
      return nodes.value
    } catch (cause) {
      error.value = errorMessage(cause)
      return nodes.value
    } finally {
      loading.value = false
    }
  }

  /** SSE `node.health`: {nodeId, state: online|stale|offline, ...}. */
  function applyHealthEvent(data: Record<string, unknown>): void {
    const nodeId = pickString(data, 'nodeId', 'node_id', 'id')
    if (!nodeId) return
    const state = (pickString(asRecord(data), 'state', 'status') ?? '').toLowerCase()
    const status: NodeStatus | undefined =
      state === 'online' ? 'online' : state === 'stale' ? 'recently_lost' : state === 'offline' ? 'offline' : undefined
    // Unknown state: keep the last known status instead of guessing.
    if (!status) return
    const node = nodes.value.find((item) => item.id === nodeId)
    if (node) node.status = status
  }

  function reset(): void {
    nodes.value = []
    loading.value = false
    error.value = ''
    loaded.value = false
  }

  return {
    nodes,
    loading,
    error,
    loaded,
    byId,
    activeNodes,
    load,
    applyHealthEvent,
    reset,
  }
})
