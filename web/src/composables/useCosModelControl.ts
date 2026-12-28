import { computed, ref, watch, type ComputedRef, type Ref } from 'vue'
import type { Agent } from '../api/types'
import type { ExecutionNode } from '../api/nodes'
import { errorMessage } from '../api/client'
import { patchAgentConfig } from '../api/agents'
import { refreshNodeModels } from '../api/nodes'
import { resolveCosStatus, type CosStatus } from '../lib/cosStatus'
import {
  matchNodeRuntime,
  modelErrorForRuntime,
  modelHintForRuntime,
  modelOptionsForRuntime,
  modelSourceForRuntime,
  nodeRuntimeOptions,
  type NodeRuntimeOption,
} from '../lib/nodeRuntimes'
import type { ModelOption, ModelSource } from '../lib/models'
import { useCoSStore } from '../stores/cos'
import { useNodesStore } from '../stores/nodes'

export interface CosModelControlOptions {
  /** Distinguishes ModelPicker search reset keys between mounted shells. */
  resetKeyPrefix?: string
}

export interface CosModelControl {
  cosId: ComputedRef<string>
  cosAgent: ComputedRef<Agent | null>
  status: ComputedRef<CosStatus>
  cosNode: ComputedRef<ExecutionNode | undefined>
  cosRuntime: ComputedRef<NodeRuntimeOption | undefined>
  modelOptions: ComputedRef<ModelOption[]>
  modelSource: ComputedRef<ModelSource | undefined>
  modelResetKey: ComputedRef<string>
  modelError: ComputedRef<string>
  modelHintText: ComputedRef<string>
  modelsRetrying: Ref<boolean>
  modelPanelOpen: Ref<boolean>
  selectedModel: Ref<string>
  modelBusy: Ref<boolean>
  restarting: Ref<boolean>
  actionError: Ref<string>
  toggleModelPanel: () => void
  restartCos: () => Promise<void>
  retryCosModels: () => Promise<void>
  chooseModel: (value: string) => Promise<void>
}

/**
 * CoS model recovery state shared by the global CosAlert strip and CoSChat.
 *
 * One home for runtime matching, model candidates, recovery reasons/hints,
 * model-list refresh, model change and restart. Restart always goes through
 * the CoS store so the agent projection is patched immediately (with an
 * optimistic recovered fallback when the hub omits the agent body) and the
 * full CoS info is refreshed afterwards; both shells observe the same state.
 */
export function useCosModelControl(options: CosModelControlOptions = {}): CosModelControl {
  const cos = useCoSStore()
  const nodes = useNodesStore()
  const resetKeyPrefix = options.resetKeyPrefix ?? 'cos'

  const cosId = computed(() => cos.id)
  const cosAgent = computed<Agent | null>(() => cos.agent)
  const status = computed(() => resolveCosStatus(cosAgent.value, nodes.nodes))

  const cosNode = computed(() => {
    const id = cosAgent.value?.nodeId
    return id ? nodes.byId.get(id) : undefined
  })
  const runtimeOptions = computed<NodeRuntimeOption[]>(() => nodeRuntimeOptions(cosNode.value))
  const cosRuntime = computed<NodeRuntimeOption | undefined>(() => {
    const rawConfig = cos.info?.config ?? {}
    const configRuntime = typeof rawConfig.runtime === 'string' ? rawConfig.runtime : undefined
    return matchNodeRuntime(runtimeOptions.value, [
      cos.info?.effectiveConfig?.runtime,
      configRuntime,
      cosAgent.value?.runtime,
    ])
  })
  const modelOptions = computed(() => modelOptionsForRuntime(cosRuntime.value))
  const modelSource = computed(() => modelSourceForRuntime(cosRuntime.value))
  const modelHint = computed(() => modelHintForRuntime(cosRuntime.value))
  const modelRefreshError = ref('')
  const modelsRetrying = ref(false)
  const noNodeReason = computed(() => {
    if (!cosAgent.value?.nodeId) return 'CoS 所在执行节点未知，无法获取模型列表。'
    if (!cosNode.value) return '找不到 CoS 所在执行节点，无法获取模型列表。'
    if (!cosRuntime.value) return '该节点没有上报 CoS 使用的 Runtime，无法获取模型列表。'
    return ''
  })
  const modelError = computed(() => {
    if (noNodeReason.value) return noNodeReason.value
    const base = modelErrorForRuntime(cosRuntime.value, modelRefreshError.value, nodes.error)
    if (base) return base
    if (!modelOptions.value.length) {
      if (cosRuntime.value?.modelsStatus === 'unsupported' || cosRuntime.value?.modelsSource === 'none') {
        return '该 runtime 不支持自动获取模型列表，无法换模型。'
      }
      return '模型列表获取失败：节点暂未上报模型列表。'
    }
    return ''
  })
  const modelHintText = computed(() => {
    if (status.value.offline.offline && !modelOptions.value.length) {
      const machine = status.value.nodeName ? ` ${status.value.nodeName}` : ''
      return `CoS 所在机器${machine} 离线，且没有可用模型列表，暂时不能换模型。`
    }
    return modelHint.value
  })
  const modelResetKey = computed(
    () => `${resetKeyPrefix}:${cosAgent.value?.nodeId ?? ''}:${cosRuntime.value?.id ?? ''}`,
  )

  const modelPanelOpen = ref(false)
  const selectedModel = ref('')
  const modelBusy = ref(false)
  const restarting = ref(false)
  const actionError = ref('')

  watch(
    () => status.value.state,
    (state) => {
      if (state === 'ok') {
        modelPanelOpen.value = false
        actionError.value = ''
      }
    },
  )

  function toggleModelPanel(): void {
    if (modelPanelOpen.value) {
      modelPanelOpen.value = false
      return
    }
    selectedModel.value = cosAgent.value?.model ?? ''
    actionError.value = ''
    modelPanelOpen.value = true
  }

  async function restartCos(): Promise<void> {
    if (!cosId.value || restarting.value || modelBusy.value) return
    restarting.value = true
    actionError.value = ''
    try {
      const result = await cos.restart()
      if (result?.error) actionError.value = `重启失败：${result.error}`
      else modelPanelOpen.value = false
    } catch (cause) {
      actionError.value = `重启失败：${errorMessage(cause)}`
    } finally {
      restarting.value = false
    }
  }

  async function retryCosModels(): Promise<void> {
    if (modelsRetrying.value) return
    modelsRetrying.value = true
    modelRefreshError.value = ''
    actionError.value = ''
    try {
      let node = cosNode.value
      if (!node) {
        await nodes.load(true)
        node = cosNode.value
      }
      if (!node) {
        modelRefreshError.value = '找不到 CoS 所在执行节点，无法刷新模型列表。'
        return
      }
      const updated = await refreshNodeModels(node.id, cosRuntime.value?.id)
      if (updated) {
        const index = nodes.nodes.findIndex((item) => item.id === updated.id)
        if (index >= 0) nodes.nodes[index] = updated
        else nodes.nodes.push(updated)
      } else {
        await nodes.load(true)
      }
    } catch (cause) {
      modelRefreshError.value = `模型列表刷新失败：${errorMessage(cause)}`
    } finally {
      modelsRetrying.value = false
    }
  }

  async function chooseModel(value: string): Promise<void> {
    const id = cosId.value
    if (!id || !value || modelBusy.value) return
    if (status.value.offline.offline && !modelOptions.value.length) {
      actionError.value = modelHintText.value
      return
    }
    modelBusy.value = true
    actionError.value = ''
    selectedModel.value = value
    try {
      const patched = await patchAgentConfig(id, { model: value })
      if (patched) cos.applyAgentPatch(patched)
      const result = await cos.restart()
      if (result?.error) actionError.value = `换模型失败：${result.error}`
      else modelPanelOpen.value = false
    } catch (cause) {
      actionError.value = `换模型失败：${errorMessage(cause)}`
    } finally {
      modelBusy.value = false
    }
  }

  return {
    cosId,
    cosAgent,
    status,
    cosNode,
    cosRuntime,
    modelOptions,
    modelSource,
    modelResetKey,
    modelError,
    modelHintText,
    modelsRetrying,
    modelPanelOpen,
    selectedModel,
    modelBusy,
    restarting,
    actionError,
    toggleModelPanel,
    restartCos,
    retryCosModels,
    chooseModel,
  }
}
