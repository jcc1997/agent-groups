import type { ExecutionNode, RuntimeModelsSource, RuntimeModelsStatus } from '../api/nodes'
import type { RuntimeInfo } from '../api/types'
import { modelLabel, type ModelOption, type ModelSource } from './models'

/** Selected-node runtime capability merged with the hub's runtime display names. */
export interface NodeRuntimeOption extends RuntimeInfo {
  modelsSource?: RuntimeModelsSource
  modelsStatus?: RuntimeModelsStatus
  modelsError?: string
  modelsFetchedAt?: string
}

/**
 * Runtime choices for one execution node. The node's `capabilities.runtimes`
 * and each runtime's own `models` are the only source of truth: another node's
 * or the hub's global detection list must never leak into this selection.
 */
export function nodeRuntimeOptions(
  node: ExecutionNode | undefined,
  knownRuntimes: RuntimeInfo[] = [],
): NodeRuntimeOption[] {
  if (!node) return []
  return node.runtimes.map((cap): NodeRuntimeOption => {
    const known = knownRuntimes.find((runtime) => runtime.id === cap.id)
    return {
      id: cap.id,
      name: known?.name ?? cap.id,
      state: 'ready',
      stateRaw: 'ready',
      version: cap.version ?? known?.version,
      models: cap.models ?? [],
      modelsSource: cap.modelsSource,
      modelsStatus: cap.modelsStatus,
      modelsError: cap.modelsError,
      modelsFetchedAt: cap.modelsFetchedAt,
    }
  })
}

export function modelOptionsForRuntime(runtime: Pick<RuntimeInfo, 'models'> | undefined): ModelOption[] {
  return (runtime?.models ?? []).map((id) => ({ id, label: modelLabel(id) }))
}

export function modelSourceForRuntime(runtime: NodeRuntimeOption | undefined): ModelSource | undefined {
  const source = runtime?.modelsSource
  return source === 'probe' || source === 'catalog' ? source : undefined
}

export function modelHintForRuntime(runtime: NodeRuntimeOption | undefined): string {
  if (!runtime) return ''
  if (runtime.modelsStatus === 'unsupported') {
    return '该 runtime 暂不支持自动获取模型列表；可留空使用默认，或手动输入模型 ID。'
  }
  if (!runtime.models?.length) return '该节点暂未上报模型列表；可留空使用默认，或手动输入模型 ID。'
  if (runtime.modelsSource === 'probe') return '列表来自节点实测探测。'
  if (runtime.modelsSource === 'catalog') return '列表为候选目录，尚未逐一实测。'
  return '列表来源未标注（旧节点数据）；可用性以实际启动为准。'
}

export function modelErrorForRuntime(
  runtime: NodeRuntimeOption | undefined,
  refreshError = '',
  storeError = '',
): string {
  if (runtime?.modelsStatus === 'error') {
    return runtime.modelsError
      ? `模型列表获取失败：${runtime.modelsError}`
      : '模型列表获取失败，可重试或手动输入模型 ID。'
  }
  if (refreshError) return refreshError
  if (storeError) return `节点模型列表刷新失败：${storeError}`
  return ''
}
