<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { Agent, RuntimeInfo, Skill } from '../../api/types'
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
import type { NiumaFormValue } from '../../lib/leaderView'
import { useNodesStore } from '../../stores/nodes'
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

/**
 * Configure one existing niuma (edit only). Bosses no longer create niuma
 * from the UI (feedback 052); creation stays with the leader. The parent owns
 * the API call so the dialog stays a pure form.
 *
 * Node, runtime and model choices come from the niuma's locked node
 * capabilities (fresh `useNodesStore` reload on open), never from the hub's
 * global runtime detection list.
 */
const props = defineProps<{
  member: Agent | null
  runtimes: RuntimeInfo[]
  projects: Array<{ id: string; name: string }>
  skills: Skill[]
  submitting?: boolean
  error?: string
  onClose: () => void
  onSubmit: (value: NiumaFormValue) => void
}>()

const dialogRef = ref<HTMLFormElement | null>(null)
const { dialogAttrs } = useModalFocus({
  container: dialogRef,
  titleId: 'niuma-dialog-title',
  initialFocus: '[data-testid="niuma-config-name"]',
  onEscape: () => props.onClose(),
})

const inherited = computed(() => props.member?.inherited ?? {})
const nodesStore = useNodesStore()
const allNodes = computed(() => nodesStore.nodes)

const name = ref(props.member?.name ?? '')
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

const nodeId = ref(props.member?.nodeId ?? '')
const nodeOptions = computed(() => {
  const nodes = [...allNodes.value]
  if (nodeId.value && !nodes.some((node) => node.id === nodeId.value)) {
    nodes.push({
      id: nodeId.value,
      name: nodeId.value,
      status: 'offline',
      version: '',
      platform: '',
      arch: '',
      compatible: true,
      compatRange: '',
      updateAvailable: false,
      latestVersion: '',
      modelsRefresh: false,
      runtimes: [],
    })
  }
  return nodes
})
const selectedNode = computed(() => {
  const current = allNodes.value.find((node) => node.id === nodeId.value)
  if (current) return current
  if (!nodeId.value) return undefined
  return nodeOptions.value.find((node) => node.id === nodeId.value)
})
const runtimeId = ref(
  runtimeIdOf(props.member?.effectiveConfig?.runtime ?? props.member?.runtime ?? ''),
)
const runtimeChoices = computed<NodeRuntimeOption[]>(() =>
  nodeRuntimeOptions(selectedNode.value, props.runtimes),
)
const selectedNodeHasNoRuntime = computed(
  () => Boolean(selectedNode.value) && runtimeChoices.value.length === 0,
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
const model = ref(props.member?.effectiveConfig?.model ?? props.member?.model ?? '')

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
    if (suggestion.name && force) name.value = suggestion.name
  } catch {
    // Keeping the current name is always valid.
  } finally {
    nameRefreshing.value = false
  }
}

onMounted(() => {
  void nodesStore.load(true)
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
    data-testid="niuma-config-panel"
    @click.self="props.onClose"
  >
    <form
      ref="dialogRef"
      v-bind="dialogAttrs"
      class="create-dialog niuma-dialog"
      tabindex="-1"
      data-testid="worker-dialog"
      @submit.prevent="submit"
    >
      <div class="create-dialog-head">
        <h2 id="niuma-dialog-title">配置 niuma</h2>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </div>

      <Field label="名字" hint="可改；slug id 不可改。">
        <div class="niuma-name-row">
          <TextInput
            v-model="name"
            data-testid="niuma-config-name"
            maxlength="120"
            placeholder="显示名"
            autocomplete="off"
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

      <Field label="执行节点" hint="节点已锁定（启动后不可更换）">
        <SelectInput
          v-model="nodeId"
          data-testid="niuma-config-node"
          disabled
        >
          <option v-if="!nodeOptions.length" value="">当前节点不可用</option>
          <option v-for="node in nodeOptions" :key="node.id" :value="node.id">
            {{ node.name }} · {{ node.status === 'online' ? '在线' : '离线' }}
          </option>
        </SelectInput>
      </Field>

      <div class="niuma-runtime-grid">
        <Field label="Runtime">
          <SelectInput
            v-model="runtimeId"
            data-testid="niuma-config-runtime"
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
            所选节点没有上报任何 runtime，请先在该节点安装 / 登录 runtime。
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
              data-testid="niuma-config-model"
              placeholder="runtime 默认（可留空）"
              autocomplete="off"
            />
            <p v-if="modelHints" class="dialog-hint">{{ modelHints }}</p>
          </template>
        </Field>
      </div>

      <div class="niuma-runtime-grid">
        <Field label="工作语言">
          <SelectInput v-model="language" data-testid="niuma-config-language">
            <option value="">继承 leader</option>
            <option value="zh">中文</option>
            <option value="en">English</option>
          </SelectInput>
        </Field>
        <Field label="默认项目">
          <SelectInput v-model="projectId" data-testid="niuma-config-project">
            <option value="">继承 leader</option>
            <option v-for="project in props.projects" :key="project.id" :value="project.id">{{ project.name }}</option>
          </SelectInput>
        </Field>
      </div>

      <label class="niuma-inherit-row">
        <Switch v-model="inheritLeaderConfig" data-testid="niuma-config-inherit" />
        <span>继承 leader 的 runtime / 权限（Skills 始终单独选择）</span>
      </label>
      <p v-if="props.member && inherited.inheritLeaderConfig" class="niuma-inherit-hint">当前继承自 leader；修改并保存即覆盖。</p>

      <Field label="Niuma 人格（仅此 niuma）" hint="由 leader 为这个 niuma 配置；空时回退平台默认 Niuma 人格，不继承 leader 人格。保存后下一条消息自动生效。">
        <Textarea
          v-model="prompt"
          data-testid="niuma-config-prompt"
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
          data-testid="niuma-config-save"
          :disabled="!canSubmit"
          :loading="props.submitting"
        >
          {{ props.submitting ? '保存中…' : '保存' }}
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
.niuma-inherit-row { display: flex; align-items: center; gap: var(--space-2); font-size: var(--font-size-sm); color: var(--ink-2); line-height: var(--line-height-base); }
.niuma-inherit-hint { margin: 0; font-size: var(--font-size-xs); color: var(--muted); }
.worker-skills { display: grid; gap: var(--space-1-5); border-top: 1px dashed var(--hair); padding-top: var(--space-2); }
.worker-skills-head { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-2); flex-wrap: wrap; }
.niuma-skill-hint { font-family: var(--mono); font-size: var(--font-size-8-5); color: var(--muted); }
.dialog-error { margin: 0; font-size: var(--font-size-sm); color: var(--red); line-height: var(--line-height-relaxed); }
.dialog-hint { margin: 0; font-size: var(--font-size-10-5); color: var(--muted); line-height: var(--line-height-relaxed); }
.worker-model-retry { justify-self: start; }
@media (max-width: 720px) {
  .niuma-runtime-grid { grid-template-columns: 1fr; }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .niuma-skill-hint,
  .dialog-hint {
    font-size: 11px;
  }
}
</style>
