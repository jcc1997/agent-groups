<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Agent } from '../api/types'
import { errorMessage } from '../api/client'
import { patchAgentConfig, restartAgent } from '../api/agents'
import { refreshNodeModels } from '../api/nodes'
import { resolveCosStatus } from '../lib/cosStatus'
import {
  modelErrorForRuntime,
  modelHintForRuntime,
  modelOptionsForRuntime,
  modelSourceForRuntime,
  nodeRuntimeOptions,
  type NodeRuntimeOption,
} from '../lib/nodeRuntimes'
import { useCoSStore } from '../stores/cos'
import { useNodesStore } from '../stores/nodes'
import Button from './ui/Button.vue'
import ModelPicker from './ui/ModelPicker.vue'

/**
 * Global per-page CoS error/offline strip (desktop shell, below
 * ConnectionBanner). Error takes precedence over offline; recovery through SSE
 * `agent.status` or a reload clears it reactively.
 */
const cos = useCoSStore()
const nodes = useNodesStore()

const status = computed(() => resolveCosStatus(cos.agent, nodes.nodes))
const cosId = computed(() => cos.id)
const cosAgent = computed<Agent | null>(() => cos.agent)
const cosName = computed(() => cos.name || 'CoS')

const cosNode = computed(() => {
  const id = cosAgent.value?.nodeId
  return id ? nodes.byId.get(id) : undefined
})
const runtimeOptions = computed<NodeRuntimeOption[]>(() => nodeRuntimeOptions(cosNode.value))
const cosRuntime = computed<NodeRuntimeOption | undefined>(() => {
  const options = runtimeOptions.value
  if (!options.length) return undefined
  const rawConfig = cos.info?.config ?? {}
  const configRuntime = typeof rawConfig.runtime === 'string' ? rawConfig.runtime : ''
  const candidates = [cos.info?.effectiveConfig?.runtime, configRuntime, cosAgent.value?.runtime]
    .map((value) => (typeof value === 'string' ? value.trim().toLowerCase() : ''))
    .filter(Boolean)
    .map((value) => (value === 'claude-code' || value === 'claudecode' ? 'claude' : value))
  const match = options.find(
    (option) =>
      candidates.includes(option.id.toLowerCase()) ||
      candidates.includes((option.name || '').toLowerCase()),
  )
  return match ?? (options.length === 1 ? options[0] : undefined)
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

function applyRecoveredAgent(updated: Agent | undefined): void {
  if (updated) {
    cos.applyAgentPatch(updated)
    return
  }
  cos.applyAgentPatch({
    status: 'idle',
    statusRaw: 'idle',
    lastError: undefined,
    lastErrorKind: undefined,
    lastErrorCode: undefined,
    lastErrorAt: undefined,
  })
}

async function restartCos(): Promise<void> {
  const id = cosId.value
  if (!id || restarting.value || modelBusy.value) return
  restarting.value = true
  actionError.value = ''
  try {
    const updated = await restartAgent(id)
    applyRecoveredAgent(updated)
    modelPanelOpen.value = false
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
    const restarted = await restartAgent(id)
    applyRecoveredAgent(restarted)
    modelPanelOpen.value = false
  } catch (cause) {
    actionError.value = `换模型失败：${errorMessage(cause)}`
  } finally {
    modelBusy.value = false
  }
}
</script>

<template>
  <div
    v-if="status.state !== 'ok'"
    class="cos-alert-wrap"
    :data-state="status.state"
    data-testid="cos-alert"
    role="alert"
  >
    <div class="cos-alert">
      <div class="cos-alert-copy">
        <p class="cos-alert-message" data-testid="cos-alert-message">{{ status.message }}</p>
        <p v-if="status.detail" class="cos-alert-detail" data-testid="cos-alert-detail">{{ status.detail }}</p>
      </div>
      <div class="cos-alert-actions">
        <Button
          size="sm"
          data-testid="cos-alert-restart"
          :loading="restarting"
          :disabled="!cosId || restarting || modelBusy"
          :on-click="restartCos"
        >{{ restarting ? '正在重启…' : '重启' }}</Button>
        <Button
          size="sm"
          data-testid="cos-alert-change-model"
          :disabled="!cosId || modelBusy || restarting"
          :on-click="toggleModelPanel"
        >{{ modelPanelOpen ? '收起换模型' : '换模型' }}</Button>
      </div>
    </div>
    <p v-if="actionError" class="cos-alert-error" data-testid="cos-alert-error" role="alert">{{ actionError }}</p>
    <div
      v-if="modelPanelOpen"
      class="cos-alert-model"
      data-testid="cos-model-panel"
      role="dialog"
      aria-label="给 CoS 换模型"
    >
      <div class="cos-alert-model-head">
        <span class="cos-alert-model-title">
          给 {{ cosName }} 换模型
          <small>当前：{{ cosAgent?.model || cosAgent?.runtime || '—' }}</small>
        </span>
        <button
          type="button"
          class="cos-alert-model-close"
          aria-label="关闭换模型"
          data-testid="cos-model-close"
          @click="modelPanelOpen = false"
        >×</button>
      </div>
      <p v-if="modelBusy" class="cos-alert-model-busy" data-testid="cos-model-saving">正在应用新模型并重启…</p>
      <ModelPicker
        input-label="搜索 CoS 模型"
        :options="modelOptions"
        :model-value="selectedModel"
        :source="modelSource"
        :error="modelError"
        :hint="modelHintText"
        :retrying="modelsRetrying"
        :reset-key="`cos:${cosAgent?.nodeId ?? ''}:${cosRuntime?.id ?? ''}`"
        @update:model-value="chooseModel"
        @retry="retryCosModels"
      />
    </div>
  </div>
</template>

<style scoped>
.cos-alert-wrap {
  position: relative;
  flex: 0 0 auto;
  display: grid;
  gap: var(--space-1-5);
  padding: var(--space-2) var(--space-4);
  border-bottom: 1px solid var(--red);
  background: var(--red-soft);
}
.cos-alert {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  flex-wrap: wrap;
}
.cos-alert-copy { min-width: 0; display: grid; gap: 2px; }
.cos-alert-message { font-size: 12px; font-weight: 600; line-height: 1.5; color: var(--ink); }
.cos-alert-detail { font-size: 10.5px; line-height: 1.5; color: var(--ink-2); overflow-wrap: anywhere; }
.cos-alert-actions { display: flex; align-items: center; gap: var(--space-1-5); flex: 0 0 auto; }
.cos-alert-error { font-size: 11px; line-height: 1.5; color: var(--red); }
.cos-alert-model {
  position: absolute;
  top: calc(100% + 4px);
  left: var(--space-4);
  z-index: 30;
  width: min(440px, calc(100vw - 32px));
  display: grid;
  gap: var(--space-2);
  padding: var(--space-2-5);
  border: 1px solid var(--hair-strong);
  border-radius: 8px;
  background: var(--sheet);
  box-shadow: var(--shadow);
}
.cos-alert-model-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-2); }
.cos-alert-model-title { display: grid; gap: 2px; font-size: 12px; font-weight: 600; color: var(--ink); }
.cos-alert-model-title small { font-size: 10px; font-weight: 400; color: var(--muted); }
.cos-alert-model-close {
  border: 0;
  background: none;
  color: var(--muted);
  font-size: 15px;
  line-height: 1;
  padding: 0 var(--space-1);
  cursor: pointer;
}
.cos-alert-model-close:hover { color: var(--ink); }
.cos-alert-model-busy { font-size: 11px; color: var(--amber); }
</style>
