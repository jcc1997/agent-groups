<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { Agent, RuntimeInfo, Skill } from '../../api/types'
import { refreshNodeModels } from '../../api/nodes'
import { errorMessage } from '../../api/client'
import { suggestAgentName } from '../../api/agents'
import {
  modelErrorForRuntime,
  modelHintForRuntime,
  modelOptionsForRuntime,
  modelSourceForRuntime,
  nodeRuntimeOptions,
  type NodeRuntimeOption,
} from '../../lib/nodeRuntimes'
import type { NiumaFormValue } from '../../lib/leaderView'
import { useNodesStore } from '../../stores/nodes'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import Icon from '../Icon.vue'
import IconButton from '../ui/IconButton.vue'
import ModelPicker from '../ui/ModelPicker.vue'
import SelectInput from '../ui/SelectInput.vue'
import SkillChecklist from '../ui/SkillChecklist.vue'
import Switch from '../ui/Switch.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'

/**
 * Create / configure one niuma (real fields: name, node, runtime, model,
 * prompt, skills, inherit, language, default project). The parent owns the API
 * call so the dialog stays a pure form.
 *
 * Node, runtime and model choices come from the selected node's capabilities
 * (fresh `useNodesStore` reload on open), never from the hub's global runtime
 * detection list.
 */
const props = defineProps<{
  mode: 'create' | 'edit'
  member: Agent | null
  leaderId: string
  leaderName?: string
  leaderNodeId?: string
  leaderRuntime?: string
  leaderModel?: string
  runtimes: RuntimeInfo[]
  projects: Array<{ id: string; name: string }>
  skills: Skill[]
  submitting?: boolean
  error?: string
  onClose: () => void
  onSubmit: (value: NiumaFormValue) => void
}>()

const inherited = computed(() => props.member?.inherited ?? {})
const nodesStore = useNodesStore()
const allNodes = computed(() => nodesStore.nodes)
const onlineNodes = computed(() => allNodes.value.filter((node) => node.status === 'online'))

const name = ref(props.member?.name ?? '')
const nameTouched = ref(false)
const prompt = ref(props.member?.effectiveConfig?.prompt ?? '')
const selectedSkills = ref<string[]>([...(props.member?.effectiveConfig?.skills ?? [])])
const inheritLeaderConfig = ref(props.member?.effectiveConfig?.inheritLeaderConfig ?? true)
const language = ref(props.member?.effectiveConfig?.language ?? props.member?.language ?? '')
const projectId = ref(props.member?.effectiveConfig?.defaultProjectId ?? '')

/** Normalize a display runtime name ("DSH", "Fake (dev/E2E)") back to its id. */
function runtimeIdOf(value: string | undefined): string {
  if (!value || value === '—') return ''
  const lower = value.toLowerCase()
  const match = props.runtimes.find((item) => item.id === value || item.name === value || item.id === lower)
  return match?.id ?? value
}

const nodeId = ref(
  props.mode === 'edit'
    ? (props.member?.nodeId ?? props.leaderNodeId ?? '')
    : (onlineNodes.value.find((node) => node.id === props.leaderNodeId)?.id ?? onlineNodes.value[0]?.id ?? ''),
)
const nodeLocked = computed(() => props.mode === 'edit')

const nodeOptions = computed(() => {
  if (props.mode !== 'edit') return onlineNodes.value
  const online = [...onlineNodes.value]
  const current = allNodes.value.find((node) => node.id === nodeId.value)
  if (current && !online.some((node) => node.id === current.id)) online.push(current)
  return online
})
const selectedNode = computed(() => {
  if (props.mode !== 'edit') return onlineNodes.value.find((node) => node.id === nodeId.value)
  return allNodes.value.find((node) => node.id === nodeId.value)
})
const selectedNodeHasNoRuntime = computed(
  () => Boolean(selectedNode.value) && runtimeChoices.value.length === 0,
)

const runtimeId = ref(
  runtimeIdOf(props.member?.effectiveConfig?.runtime ?? props.member?.runtime ?? props.leaderRuntime ?? ''),
)
const runtimeChoices = computed<NodeRuntimeOption[]>(() =>
  nodeRuntimeOptions(selectedNode.value, props.runtimes),
)
const activeRuntime = computed<NodeRuntimeOption | undefined>(() =>
  runtimeChoices.value.find((item) => item.id === runtimeId.value) ?? runtimeChoices.value[0],
)
const modelOptions = computed(() => modelOptionsForRuntime(activeRuntime.value))
const modelSource = computed(() => modelSourceForRuntime(activeRuntime.value))
const modelHints = computed(() => modelHintForRuntime(activeRuntime.value))
const modelRefreshError = ref('')
const modelsRetrying = ref(false)
const modelError = computed(() =>
  modelErrorForRuntime(activeRuntime.value, modelRefreshError.value, nodesStore.error),
)
const model = ref(props.member?.effectiveConfig?.model ?? props.member?.model ?? props.leaderModel ?? '')

watch(
  onlineNodes,
  (list) => {
    if (props.mode === 'edit') return
    if (list.some((node) => node.id === nodeId.value)) return
    nodeId.value = list.find((node) => node.id === props.leaderNodeId)?.id ?? list[0]?.id ?? ''
  },
  { immediate: true },
)

watch(
  runtimeChoices,
  (list) => {
    if (!list.some((item) => item.id === runtimeId.value)) runtimeId.value = list[0]?.id ?? ''
  },
  { immediate: true },
)

function clearModelForSwitch(): void {
  model.value = ''
  modelRefreshError.value = ''
}

watch(nodeId, (next, previous) => {
  if (nodeLocked.value || next === previous) return
  if (previous) clearModelForSwitch()
  const list = runtimeChoices.value
  if (!list.some((item) => item.id === runtimeId.value)) runtimeId.value = list[0]?.id ?? ''
})

watch(runtimeId, (next, previous) => {
  if (next === previous) return
  if (previous) clearModelForSwitch()
})

async function retryModels(): Promise<void> {
  if (modelsRetrying.value) return
  modelsRetrying.value = true
  modelRefreshError.value = ''
  try {
    const node = selectedNode.value
    if (nodeId.value && node?.modelsRefresh) {
      try {
        const refreshed = await refreshNodeModels(nodeId.value, runtimeId.value || undefined)
        if (refreshed) {
          const index = nodesStore.nodes.findIndex((item) => item.id === refreshed.id)
          if (index >= 0) nodesStore.nodes[index] = refreshed
        }
      } catch (cause) {
        modelRefreshError.value = `模型列表刷新失败：${errorMessage(cause)}`
      }
    }
    await nodesStore.load(true)
  } finally {
    modelsRetrying.value = false
  }
}

const nameRefreshing = ref(false)
async function refreshName(force = false): Promise<void> {
  if (nameRefreshing.value) return
  nameRefreshing.value = true
  try {
    const suggestion = await suggestAgentName()
    if (suggestion.name && (force || !nameTouched.value)) name.value = suggestion.name
  } catch {
    // Blank name is still valid: the hub generates one on create.
  } finally {
    nameRefreshing.value = false
  }
}

onMounted(() => {
  void nodesStore.load(true)
  if (props.mode === 'create' && !name.value) void refreshName(false)
})

const canSubmit = computed(() => !props.submitting && Boolean(prompt.value.trim()))

function submit(): void {
  if (!canSubmit.value) return
  props.onSubmit({
    name: name.value.trim(),
    prompt: prompt.value.trim(),
    skills: [...selectedSkills.value],
    nodeId: nodeId.value || undefined,
    runtime: runtimeId.value || undefined,
    model: model.value.trim() || undefined,
    inheritLeaderConfig: inheritLeaderConfig.value,
    language: language.value,
    projectId: projectId.value,
  })
}

function updateSkills(ids: string[]): void {
  selectedSkills.value = ids
}
</script>

<template>
  <div
    class="create-backdrop"
    :data-testid="props.mode === 'edit' ? 'niuma-config-panel' : 'niuma-dialog'"
    @click.self="props.onClose"
  >
    <form class="create-dialog niuma-dialog" data-testid="worker-dialog" @submit.prevent="submit">
      <div class="create-dialog-head">
        <h2>{{ props.mode === 'create' ? '创建 niuma' : '配置 niuma' }}</h2>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </div>

      <Field label="名字" :hint="props.mode === 'create' ? '留空由系统生成名字；可点右侧刷新。' : '可改；slug id 不可改。'">
        <div class="niuma-name-row">
          <TextInput
            v-model="name"
            :data-testid="props.mode === 'edit' ? 'niuma-config-name' : 'worker-name-input'"
            maxlength="120"
            placeholder="例如：阿岚"
            autocomplete="off"
            @input="nameTouched = true"
          />
          <IconButton
            label="重新生成名称"
            data-testid="worker-name-refresh"
            :on-click="() => refreshName(true)"
          >
            <Icon name="refresh" :size="14" />
          </IconButton>
        </div>
      </Field>

      <Field label="执行节点" :hint="nodeLocked ? '节点已锁定（启动后不可更换）' : '创建后启动时锁定；沿用 leader 节点。'">
        <SelectInput
          v-model="nodeId"
          :data-testid="props.mode === 'edit' ? 'niuma-config-node' : 'worker-node-select'"
          :disabled="nodeLocked || !nodeOptions.length"
        >
          <option v-if="!nodeOptions.length" value="">{{ nodeLocked ? '当前节点不可用' : '没有在线的执行节点' }}</option>
          <option v-for="node in nodeOptions" :key="node.id" :value="node.id">
            {{ node.name }} · {{ node.status === 'online' ? '在线' : '离线' }}
          </option>
        </SelectInput>
      </Field>

      <div class="niuma-runtime-grid">
        <Field label="Runtime">
          <SelectInput
            v-model="runtimeId"
            :data-testid="props.mode === 'edit' ? 'niuma-config-runtime' : 'worker-runtime-select'"
            :disabled="!runtimeChoices.length"
          >
            <option v-if="!runtimeChoices.length" value="">所选节点没有上报 runtime</option>
            <option v-for="item in runtimeChoices" :key="item.id" :value="item.id">
              {{ item.name }}{{ item.version ? ` · ${item.version}` : '' }}
            </option>
          </SelectInput>
          <p
            v-if="selectedNodeHasNoRuntime"
            class="dialog-hint"
            data-testid="worker-node-no-runtime"
          >
            所选节点没有上报任何 runtime，请选择其他节点或先在该节点安装 / 登录 runtime。
          </p>
        </Field>
        <Field label="模型">
          <ModelPicker
            v-if="modelOptions.length"
            v-model="model"
            :options="modelOptions"
            :source="modelSource"
            :error="modelError"
            :hint="modelHints"
            :loading="nodesStore.loading && !selectedNode"
            :retrying="modelsRetrying"
            :reset-key="`${nodeId}|${activeRuntime?.id ?? ''}`"
            @retry="retryModels"
          />
          <template v-else>
            <p v-if="modelError" class="dialog-error" role="alert" data-testid="worker-model-error">{{ modelError }}</p>
            <button
              v-if="modelError"
              type="button"
              class="btn worker-model-retry"
              data-testid="worker-model-retry"
              :disabled="modelsRetrying"
              @click="retryModels"
            >
              {{ modelsRetrying ? '重试中…' : '重试获取模型列表' }}
            </button>
            <TextInput
              v-model="model"
              :data-testid="props.mode === 'edit' ? 'niuma-config-model' : 'worker-model-input'"
              placeholder="runtime 默认（可留空）"
              autocomplete="off"
            />
            <p v-if="modelHints" class="dialog-hint">{{ modelHints }}</p>
          </template>
        </Field>
      </div>

      <div class="niuma-runtime-grid">
        <Field label="工作语言">
          <SelectInput v-model="language" :data-testid="props.mode === 'edit' ? 'niuma-config-language' : 'worker-language-select'">
            <option value="">继承 leader</option>
            <option value="zh">中文</option>
            <option value="en">English</option>
          </SelectInput>
        </Field>
        <Field label="默认项目">
          <SelectInput v-model="projectId" :data-testid="props.mode === 'edit' ? 'niuma-config-project' : 'worker-project-select'">
            <option value="">继承 leader</option>
            <option v-for="project in props.projects" :key="project.id" :value="project.id">{{ project.name }}</option>
          </SelectInput>
        </Field>
      </div>

      <label class="niuma-inherit-row">
        <Switch v-model="inheritLeaderConfig" :data-testid="props.mode === 'edit' ? 'niuma-config-inherit' : 'worker-inherit'" />
        <span>继承 leader 的 runtime / 权限（Skills 始终单独选择）</span>
      </label>
      <p v-if="props.member && inherited.inheritLeaderConfig" class="niuma-inherit-hint">当前继承自 leader；修改并保存即覆盖。</p>

      <Field label="Niuma 人格（仅此 niuma）" hint="由 leader 为这个 niuma 配置；空时回退平台默认 Niuma 人格，不继承 leader 人格。保存后需停止→再启动该 niuma 生效。">
        <Textarea
          v-model="prompt"
          :data-testid="props.mode === 'edit' ? 'niuma-config-prompt' : 'worker-prompt-input'"
          rows="3"
          placeholder="这个 niuma 的职责与工作方式，例如：负责实现与自测，小步提交，交付可运行代码和证据"
        />
      </Field>

      <div class="worker-skills" data-testid="niuma-skills">
        <div class="worker-skills-head">
          <span class="field-label">该 niuma 使用的 skills</span>
          <span class="niuma-skill-hint">来自共享仓库</span>
        </div>
        <SkillChecklist
          :skills="props.skills"
          :model-value="selectedSkills"
          test-id-prefix="worker-skill"
          compact
          empty-text="共享仓库暂无条目；可在 设置 → Skills 仓库 创建。"
          :on-update="updateSkills"
        />
      </div>

      <p v-if="props.error" class="dialog-error" data-testid="worker-dialog-error" role="alert">{{ props.error }}</p>

      <div class="create-actions">
        <Button type="button" :on-click="props.onClose">取消</Button>
        <Button
          type="submit"
          variant="solid"
          :data-testid="props.mode === 'edit' ? 'niuma-config-save' : 'worker-submit'"
          :disabled="!canSubmit"
          :loading="props.submitting"
        >
          {{ props.submitting ? '保存中…' : props.mode === 'create' ? '创建 niuma' : '保存并热更' }}
        </Button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.niuma-name-row { display: flex; gap: var(--space-1-5); align-items: stretch; }
.niuma-name-row .input { flex: 1; min-width: 0; }
.niuma-name-row :deep(.icon-btn) { width: 38px; height: 38px; flex: 0 0 auto; }
.niuma-runtime-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--space-2-5); }
.niuma-inherit-row { display: flex; align-items: center; gap: var(--space-2); font-size: 11px; color: var(--ink-2); line-height: 1.5; }
.niuma-inherit-hint { margin: 0; font-size: 10px; color: var(--muted); }
.worker-skills { display: grid; gap: var(--space-1-5); border-top: 1px dashed var(--hair); padding-top: var(--space-2); }
.worker-skills-head { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-2); flex-wrap: wrap; }
.niuma-skill-hint { font-family: var(--mono); font-size: 8.5px; color: var(--muted); }
.dialog-error { margin: 0; font-size: 11px; color: var(--red); line-height: 1.6; }
.dialog-hint { margin: 0; font-size: 10.5px; color: var(--muted); line-height: 1.6; }
.worker-model-retry { justify-self: start; }
@media (max-width: 720px) {
  .niuma-runtime-grid { grid-template-columns: 1fr; }
}
</style>
