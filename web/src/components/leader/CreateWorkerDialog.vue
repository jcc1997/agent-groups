<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { Agent, RuntimeInfo } from '../../api/types'
import { refreshNodeModels } from '../../api/nodes'
import { errorMessage } from '../../api/client'
import { suggestAgentName } from '../../api/agents'
import { useModalFocus } from '../../composables/useModalFocus'
import {
  modelErrorForRuntime,
  modelHintForRuntime,
  modelOptionsForRuntime,
  modelSourceForRuntime,
  nodeRuntimeOptions,
  type NodeRuntimeOption,
} from '../../lib/nodeRuntimes'
import { useNodesStore } from '../../stores/nodes'
import { useSkillsStore } from '../../stores/skills'
import { useTeamStore } from '../../stores/team'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import Icon from '../ui/Icon.vue'
import IconButton from '../ui/IconButton.vue'
import ModelPicker from '../ui/ModelPicker.vue'
import SelectInput from '../ui/SelectInput.vue'
import SkillChecklist from '../ui/SkillChecklist.vue'
import Switch from '../ui/Switch.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'

const props = defineProps<{
  leader: Agent
  runtimes: RuntimeInfo[]
  projects?: Array<{ id: string; name: string }>
  onClose: () => void
  onCreated?: (worker: Agent) => void
}>()

const dialogRef = ref<HTMLFormElement | null>(null)
const { dialogAttrs } = useModalFocus({
  container: dialogRef,
  titleId: 'create-worker-dialog-title',
  initialFocus: '[data-testid="worker-name-input"]',
  onEscape: () => props.onClose(),
})

const team = useTeamStore()
const skillsStore = useSkillsStore()
const nodesStore = useNodesStore()
const selectedSkills = ref<string[]>([])
const name = ref('')
const nameTouched = ref(false)
const nameRefreshing = ref(false)

function runtimeIdOf(value: string | undefined): string {
  if (!value || value === '—') return ''
  const lower = value.toLowerCase()
  const match = props.runtimes.find(
    (item) => item.id === value || item.name === value || item.id === lower,
  )
  return match?.id ?? value
}

const onlineNodes = computed(() => nodesStore.nodes.filter((node) => node.status === 'online'))
const nodeId = ref(
  onlineNodes.value.find((node) => node.id === props.leader.nodeId)?.id ??
    onlineNodes.value[0]?.id ??
    '',
)
const selectedNode = computed(() => onlineNodes.value.find((node) => node.id === nodeId.value))
const runtimeChoices = computed<NodeRuntimeOption[]>(() =>
  nodeRuntimeOptions(selectedNode.value, props.runtimes),
)
const selectedNodeHasNoRuntime = computed(
  () => Boolean(selectedNode.value) && runtimeChoices.value.length === 0,
)
const runtimeId = ref(
  runtimeIdOf(props.leader.effectiveConfig?.runtime ?? props.leader.runtime ?? '') ||
    runtimeChoices.value[0]?.id ||
    '',
)
const activeRuntime = computed<NodeRuntimeOption | undefined>(
  () => runtimeChoices.value.find((item) => item.id === runtimeId.value) ?? runtimeChoices.value[0],
)
const modelOptions = computed(() => modelOptionsForRuntime(activeRuntime.value))
const modelSource = computed(() => modelSourceForRuntime(activeRuntime.value))
const modelHint = computed(() => modelHintForRuntime(activeRuntime.value))
const modelRefreshError = ref('')
const modelsRetrying = ref(false)
const modelError = computed(() =>
  modelErrorForRuntime(activeRuntime.value, modelRefreshError.value, nodesStore.error),
)
const model = ref('')
const projectId = ref('')
const prompt = ref('')
const inherit = ref(true)
const language = ref('')

watch(
  onlineNodes,
  (list) => {
    if (list.some((node) => node.id === nodeId.value)) return
    nodeId.value = list.find((node) => node.id === props.leader.nodeId)?.id ?? list[0]?.id ?? ''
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
  if (next === previous) return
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

async function refreshName(force = false): Promise<void> {
  if (nameRefreshing.value) return
  nameRefreshing.value = true
  try {
    const suggestion = await suggestAgentName()
    if (suggestion.name && (force || !nameTouched.value)) name.value = suggestion.name
  } catch {
    // Blank name is still valid; the hub generates one on create.
  } finally {
    nameRefreshing.value = false
  }
}

const canSubmit = computed(() => !team.creating && Boolean(prompt.value.trim()))

function updateSkills(ids: string[]): void {
  selectedSkills.value = ids
}

onMounted(() => {
  void refreshName(false)
  void skillsStore.load(true)
  void nodesStore.load(true)
})

async function submit(): Promise<void> {
  if (!canSubmit.value) return
  const worker = await team.create(props.leader.id, {
    name: name.value.trim(),
    nodeId: nodeId.value || undefined,
    runtime: runtimeId.value || undefined,
    model: model.value.trim() || undefined,
    projectId: projectId.value || undefined,
    prompt: prompt.value.trim(),
    inherit: inherit.value,
    language: language.value || undefined,
    ...(selectedSkills.value.length ? { skills: selectedSkills.value } : {}),
  })
  if (worker) {
    props.onCreated?.(worker)
    props.onClose()
  }
}
</script>

<template>
  <div class="create-backdrop" @click.self="props.onClose">
    <form
      ref="dialogRef"
      v-bind="dialogAttrs"
      class="create-dialog worker-dialog"
      tabindex="-1"
      data-testid="worker-dialog"
      @submit.prevent="submit"
    >
      <div class="create-dialog-head">
        <div>
          <div class="kicker">NIUMA · 团队</div>
          <h2 id="create-worker-dialog-title">创建 niuma</h2>
        </div>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </div>

      <Field label="名称">
        <div class="worker-name-row">
          <TextInput v-model="name" data-testid="worker-name-input" maxlength="120" placeholder="留空自动生成名字" autocomplete="off" @input="nameTouched = true" />
          <IconButton label="重新生成名称" data-testid="worker-name-refresh" :on-click="() => refreshName(true)">
            <Icon name="refresh" :size="14" />
          </IconButton>
        </div>
      </Field>

      <Field label="执行节点" hint="可选手动指定；runtime / 模型只列该节点实际上报的。">
        <SelectInput v-model="nodeId" data-testid="worker-node-select" :disabled="!onlineNodes.length">
          <option v-if="!onlineNodes.length" value="">没有在线的执行节点</option>
          <option v-for="node in onlineNodes" :key="node.id" :value="node.id">
            {{ node.name }} · {{ node.status === 'online' ? '在线' : '离线' }}
          </option>
        </SelectInput>
      </Field>

      <div class="form-grid">
        <Field label="Runtime">
          <SelectInput v-model="runtimeId" data-testid="worker-runtime-select" :disabled="!runtimeChoices.length">
            <option v-if="!runtimeChoices.length" value="">所选节点没有上报 runtime</option>
            <option v-for="runtime in runtimeChoices" :key="runtime.id" :value="runtime.id">
              {{ runtime.name }}{{ runtime.version ? ` · ${runtime.version}` : '' }}
            </option>
          </SelectInput>
          <p v-if="selectedNodeHasNoRuntime" class="dialog-hint" data-testid="worker-node-no-runtime">
            所选节点没有上报任何 runtime，请选择其他节点或先在该节点安装 / 登录 runtime。
          </p>
        </Field>
        <Field label="模型">
          <ModelPicker
            v-if="modelOptions.length"
            input-label="搜索成员模型"
            v-model="model"
            :options="modelOptions"
            :source="modelSource"
            :error="modelError"
            :hint="modelHint"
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
              data-testid="worker-model-input"
              placeholder="runtime 默认（可留空）"
              autocomplete="off"
            />
            <p v-if="modelHint" class="dialog-hint">{{ modelHint }}</p>
          </template>
        </Field>
      </div>

      <div class="form-grid">
        <Field v-if="props.projects?.length" label="默认项目">
          <SelectInput v-model="projectId" data-testid="worker-project-select">
            <option value="">继承 leader</option>
            <option v-for="project in props.projects" :key="project.id" :value="project.id">{{ project.name }}</option>
          </SelectInput>
        </Field>
        <Field label="工作语言">
          <SelectInput v-model="language" data-testid="worker-language-select">
            <option value="">继承 leader</option>
            <option value="zh">中文</option>
            <option value="en">English</option>
          </SelectInput>
        </Field>
      </div>

      <Field label="专属 prompt" hint="niuma 的职责与工作方式；创建后 leader 可修改。">
        <Textarea v-model="prompt" data-testid="worker-prompt-input" rows="3" placeholder="例如：负责实现与自测，小步提交，交付可运行代码和证据" />
      </Field>

      <div class="worker-skills" data-testid="worker-skills">
        <div class="worker-skills-head">
          <span class="field-label">Skills</span>
        </div>
        <p v-if="skillsStore.available === false" class="dialog-hint">
          Skills 暂不可用，可稍后补选。
        </p>
        <SkillChecklist
          v-else
          :skills="skillsStore.selectable()"
          :model-value="selectedSkills"
          test-id-prefix="worker-skill"
          compact
          :on-update="updateSkills"
        />
      </div>

      <label class="worker-inherit">
        <Switch v-model="inherit" data-testid="worker-inherit" />
        <span>继承 leader 的 runtime / 权限</span>
      </label>

      <p v-if="team.createError" class="dialog-error" data-testid="worker-dialog-error" role="alert">
        {{ team.createError }}
      </p>

      <div class="create-actions">
        <Button type="button" :on-click="props.onClose">取消</Button>
        <Button type="submit" variant="solid" data-testid="worker-submit" :disabled="!canSubmit" :loading="team.creating">
          {{ team.creating ? '创建中…' : '创建 niuma' }}
        </Button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.worker-name-row { display: flex; gap: var(--space-1-5); align-items: stretch; }
.worker-name-row .input { flex: 1; min-width: 0; }
.worker-name-row :deep(.icon-btn) { width: 38px; height: 38px; flex: 0 0 auto; }
.worker-skills { display: grid; gap: var(--space-1-5); border-top: 1px dashed var(--hair); padding-top: var(--space-2); }
.worker-skills-head { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-2); flex-wrap: wrap; }
.worker-inherit { display: flex; align-items: center; gap: var(--space-2); font-size: 11px; color: var(--ink-2); line-height: 1.5; }
.dialog-error { margin: 0; font-size: 11px; color: var(--red); line-height: 1.6; }
.dialog-hint { margin: 0; font-size: 10.5px; color: var(--muted); line-height: 1.6; }
.worker-model-retry { justify-self: start; }
</style>
