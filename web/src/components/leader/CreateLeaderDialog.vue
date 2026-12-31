<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { PersonaTemplate, RuntimeInfo } from '../../api/types'
import { refreshNodeModels, type RuntimeModelsSource, type RuntimeModelsStatus } from '../../api/nodes'
import { errorMessage } from '../../api/client'
import { suggestAgentName } from '../../api/agents'
import { useModalFocus } from '../../composables/useModalFocus'
import { modelLabel, type ModelOption, type ModelSource } from '../../lib/models'
import { pickDefaultLeaderTemplate } from '../../lib/personaTemplates'
import { useMetaStore } from '../../stores/meta'
import { useNodesStore } from '../../stores/nodes'
import { usePersonaTemplatesStore } from '../../stores/personaTemplates'
import { useSkillsStore } from '../../stores/skills'
import PersonaTemplatePicker from '../persona/PersonaTemplatePicker.vue'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import Icon from '../ui/Icon.vue'
import IconButton from '../ui/IconButton.vue'
import ModelPicker from '../ui/ModelPicker.vue'
import SelectInput from '../ui/SelectInput.vue'
import SkillChecklist from '../ui/SkillChecklist.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'

const props = defineProps<{
  runtimes: RuntimeInfo[]
  submitting: boolean
  error: string
  onClose: () => void
  onSubmit: (value: { name: string; runtime: string; model?: string; prompt?: string; skills?: string[]; nodeId?: string; personaTemplateId?: string }) => void
}>()

const dialogRef = ref<HTMLFormElement | null>(null)
const { dialogAttrs } = useModalFocus({
  container: dialogRef,
  titleId: 'create-leader-dialog-title',
  initialFocus: '[data-testid="dialog-name-input"]',
  onEscape: () => props.onClose(),
})

/** Node capabilities (+ the additive models contract fields) as runtime options. */
interface DialogRuntimeInfo extends RuntimeInfo {
  modelsSource?: RuntimeModelsSource
  modelsStatus?: RuntimeModelsStatus
  modelsError?: string
  modelsFetchedAt?: string
}

const nodesStore = useNodesStore()
const onlineNodes = computed(() => nodesStore.nodes.filter((node) => node.status === 'online'))
const nodeId = ref('')
watch(
  onlineNodes,
  (list) => {
    if (!list.some((node) => node.id === nodeId.value)) nodeId.value = list[0]?.id ?? ''
  },
  { immediate: true },
)

const FALLBACK_RUNTIMES: RuntimeInfo[] = [
  { id: 'dsh', name: 'DSH', state: 'unknown', stateRaw: 'unknown', models: [] },
  { id: 'codex', name: 'Codex', state: 'unknown', stateRaw: 'unknown', models: [] },
  { id: 'claude', name: 'Claude Code', state: 'unknown', stateRaw: 'unknown', models: [] },
  { id: 'pi', name: 'Pi', state: 'unknown', stateRaw: 'unknown', models: [] },
  { id: 'opencode', name: 'OpenCode', state: 'unknown', stateRaw: 'unknown', models: [] },
]

const name = ref('')
const nameTouched = ref(false)
const prompt = ref('')
const promptTouched = ref(false)
const personaTemplateId = ref('')
const metaStore = useMetaStore()
const templateStore = usePersonaTemplatesStore()
let templateInitDone = false

const available = computed<RuntimeInfo[]>(() => {
  const ready = props.runtimes.filter((runtime) => runtime.state === 'ready')
  return ready.length ? ready : props.runtimes
})

/** A leader can only run a runtime the selected node advertises: the node's
 * capabilities.runtimes is the source of truth (not the hub's own detection).
 * Node capabilities carry id/version/models; merge display name/models from
 * the hub runtime detection when it knows the runtime. */
const selectedNode = computed(() => onlineNodes.value.find((node) => node.id === nodeId.value))
const hasNodeList = computed(() => nodesStore.nodes.length > 0)
const nodeRuntimeOptions = computed<DialogRuntimeInfo[]>(() => {
  const node = selectedNode.value
  if (!node) return []
  return node.runtimes.map((cap): DialogRuntimeInfo => {
    const known = props.runtimes.find((runtime) => runtime.id === cap.id)
    return {
      id: cap.id,
      name: known?.name ?? cap.id,
      state: 'ready',
      stateRaw: 'ready',
      version: cap.version ?? known?.version,
      models: cap.models?.length ? cap.models : (known?.models ?? []),
      modelsSource: cap.modelsSource,
      modelsStatus: cap.modelsStatus,
      modelsError: cap.modelsError,
      modelsFetchedAt: cap.modelsFetchedAt,
    }
  })
})
const options = computed<DialogRuntimeInfo[]>(() => {
  if (hasNodeList.value) return nodeRuntimeOptions.value
  return available.value.length ? available.value : FALLBACK_RUNTIMES
})
const selectedNodeHasNoRuntime = computed(() => hasNodeList.value && !!selectedNode.value && nodeRuntimeOptions.value.length === 0)
const noOnlineNode = computed(() => hasNodeList.value && onlineNodes.value.length === 0)
const runtimeId = ref('')

const activeRuntime = computed<DialogRuntimeInfo | undefined>(() => {
  const selected = options.value.find((runtime) => runtime.id === runtimeId.value)
  return selected ?? options.value[0]
})

const runtimeValue = computed(() => activeRuntime.value?.id ?? '')

watch(
  options,
  (list) => {
    if (!list.some((runtime) => runtime.id === runtimeId.value)) {
      runtimeId.value = (list.find((runtime) => runtime.state === 'ready') ?? list[0])?.id ?? ''
    }
  },
  { immediate: true },
)
const modelOptions = computed<ModelOption[]>(() =>
  (activeRuntime.value?.models ?? []).map((id) => ({ id, label: modelLabel(id) })),
)
/** Runtime-level source of the model list, for the 候选/实测 badge. */
const modelSource = computed<ModelSource | undefined>(() => {
  const source = activeRuntime.value?.modelsSource
  return source === 'probe' || source === 'catalog' ? source : undefined
})
const modelRefreshError = ref('')
/** Failure copy at the model field: runtime probe error first, then a failed
 * explicit refresh, then a failed node-list load (the store keeps the last
 * list and the error). */
const modelError = computed(() => {
  const runtime = activeRuntime.value
  if (runtime?.modelsStatus === 'error') {
    return runtime.modelsError ? `模型列表获取失败：${runtime.modelsError}` : '模型列表获取失败，可重试或手动输入模型 ID。'
  }
  if (modelRefreshError.value) return modelRefreshError.value
  if (nodesStore.error) return `节点模型列表刷新失败：${nodesStore.error}`
  return ''
})
const modelHint = computed(() => {
  const runtime = activeRuntime.value
  if (!runtime) return ''
  if (runtime.modelsStatus === 'unsupported') return '该 runtime 暂不支持自动获取模型列表；可留空使用默认，或手动输入模型 ID。'
  if (!runtime.models?.length) return '该节点暂未上报模型列表；可留空使用默认，或手动输入模型 ID。'
  if (runtime.modelsSource === 'probe') return '列表来自节点实测探测。'
  if (runtime.modelsSource === 'catalog') return '列表为候选目录，尚未逐一实测。'
  return '列表来源未标注（旧节点数据）；可用性以实际启动为准。'
})
const model = ref('')
const modelsRetrying = ref(false)
/** Retry a failed model-list fetch. On nodes that declare
 * `capabilities.modelsRefresh` this calls the explicit refresh endpoint for
 * the current runtime first (contract v1: a 200 only means the probe ran —
 * per-runtime status is re-read below), merges the returned node, then
 * reloads the node list either way; older nodes fall back to the reload
 * alone. Refresh failures (offline node, unsupported build, timeout) stay
 * visible next to the retry button via `modelRefreshError`. */
async function retryModels(): Promise<void> {
  if (modelsRetrying.value) return
  modelsRetrying.value = true
  modelRefreshError.value = ''
  try {
    const node = selectedNode.value
    if (nodeId.value && node?.modelsRefresh) {
      try {
        const refreshed = await refreshNodeModels(nodeId.value, runtimeValue.value || undefined)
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
// Never carry a model (or free-text model) from one runtime/node to another.
watch(nodeId, () => {
  model.value = ''
  modelRefreshError.value = ''
})
watch(runtimeValue, () => {
  model.value = ''
  modelRefreshError.value = ''
})

const skillsStore = useSkillsStore()
const selectedSkills = ref<string[]>([])
const skillsTouched = ref(false)
const nameRefreshing = ref(false)

/** Auto-generate a display name on open (blank on submit still lets the hub generate). */
async function refreshName(force = true): Promise<void> {
  if (nameRefreshing.value) return
  nameRefreshing.value = true
  try {
    const suggestion = await suggestAgentName()
    if (suggestion.name && (force || !nameTouched.value)) name.value = suggestion.name
  } catch {
    // Keep manual/blank entry usable; explicit refresh failures are non-fatal.
  } finally {
    nameRefreshing.value = false
  }
}

function updateSkills(ids: string[]): void {
  selectedSkills.value = ids
  skillsTouched.value = true
}

/** Select the default leader template and prefill the editable persona body. */
async function initPersonaTemplate(): Promise<void> {
  if (templateInitDone) return
  templateInitDone = true
  await Promise.allSettled([metaStore.load(), templateStore.load()])
  if (personaTemplateId.value) return
  const template = pickDefaultLeaderTemplate(
    templateStore.templates,
    metaStore.meta?.promptDefaults?.defaultLeaderTemplateId,
  )
  if (!template) return
  personaTemplateId.value = template.id
  if (!promptTouched.value && !prompt.value.trim()) prompt.value = template.body
}

function applyTemplate(template: PersonaTemplate): void {
  prompt.value = template.body
  promptTouched.value = true
}

onMounted(async () => {
  // Fresh node capabilities (and with them runtime model lists) on open; the
  // store boot load + SSE keeps it warm between opens, so this is one GET.
  void nodesStore.load(true)
  void refreshName(false)
  void initPersonaTemplate()
  await skillsStore.load(true)
  // Default-check repo defaultSelected entries until the user changes them.
  if (!skillsTouched.value) selectedSkills.value = [...skillsStore.defaultSelection]
})

const allUnavailable = computed(
  () => options.value.length === 0 || options.value.every((runtime) => runtime.state !== 'ready'),
)
const noDetection = computed(() => !hasNodeList.value && props.runtimes.length === 0)
const canSubmit = computed(() => !props.submitting && !allUnavailable.value && !noOnlineNode.value)

function submit(): void {
  if (!canSubmit.value) return
  props.onSubmit({
    name: name.value.trim(),
    runtime: runtimeValue.value,
    model: model.value.trim() && model.value !== '__default__' ? model.value.trim() : undefined,
    prompt: prompt.value.trim() || undefined,
    ...(personaTemplateId.value ? { personaTemplateId: personaTemplateId.value } : {}),
    ...(selectedSkills.value.length ? { skills: selectedSkills.value } : {}),
    ...(nodeId.value ? { nodeId: nodeId.value } : {}),
  })
}
</script>

<template>
  <div class="create-backdrop" @click.self="props.onClose">
    <form
      ref="dialogRef"
      v-bind="dialogAttrs"
      class="create-dialog create-leader-dialog"
      tabindex="-1"
      data-testid="create-leader-dialog"
      @submit.prevent="submit"
    >
      <div class="create-dialog-head">
        <div>
          <div class="kicker">LEADER</div>
          <h2 id="create-leader-dialog-title">创建 leader</h2>
        </div>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </div>

      <Field label="名称">
        <div class="dialog-name-row">
          <TextInput
            v-model="name"
            data-testid="dialog-name-input"
            maxlength="120"
            placeholder="留空自动生成名字"
            autocomplete="off"
            @input="nameTouched = true"
          />
          <IconButton label="重新生成名称" data-testid="dialog-name-refresh" :on-click="() => refreshName(true)">
            <Icon name="refresh" :size="14" />
          </IconButton>
        </div>
      </Field>

      <Field v-if="onlineNodes.length" label="执行节点">
        <SelectInput v-model="nodeId" data-testid="dialog-node-select">
          <option v-for="node in onlineNodes" :key="node.id" :value="node.id">{{ node.name }} · 在线</option>
        </SelectInput>
      </Field>

      <Field label="Runtime">
        <SelectInput v-model="runtimeId" data-testid="dialog-runtime-select">
          <option v-for="runtime in options" :key="runtime.id" :value="runtime.id" :disabled="runtime.state !== 'ready' && !noDetection">
            {{ runtime.name }}{{ runtime.state === 'ready' ? ` · ${runtime.version || '可用'}` : runtime.state === 'missing' ? ' · 未安装' : runtime.state === 'unsupported' ? ' · 版本不支持' : runtime.state === 'error' ? ' · 异常' : ' · 状态未知' }}
          </option>
        </SelectInput>
      </Field>

      <Field label="模型">
        <ModelPicker
          v-if="modelOptions.length"
          input-label="搜索 Leader 模型"
          v-model="model"
          :options="modelOptions"
          :source="modelSource"
          :error="modelError"
          :hint="modelHint"
          :retrying="modelsRetrying"
          :reset-key="`${nodeId}|${runtimeValue}`"
          @retry="retryModels"
        />
        <template v-else>
          <p v-if="modelError" class="dialog-error" data-testid="model-fetch-error" role="alert">{{ modelError }}</p>
          <button
            v-if="modelError"
            type="button"
            class="btn dialog-retry"
            data-testid="model-retry"
            :disabled="modelsRetrying"
            @click="retryModels"
          >
            {{ modelsRetrying ? '重试中…' : '重试获取模型列表' }}
          </button>
          <p v-if="nodesStore.loading" class="dialog-hint" data-testid="model-loading">正在获取模型列表…</p>
          <TextInput
            v-model="model"
            data-testid="dialog-model-input"
            :placeholder="runtimeValue === 'opencode' ? '留空 = 免费模型 opencode/deepseek-v4.1-flash-free' : 'runtime 默认（可留空）或输入模型 ID'"
            autocomplete="off"
          />
          <p v-if="modelHint" class="dialog-hint">{{ modelHint }}</p>
        </template>
      </Field>

      <Field label="人物模板（Persona）" hint="选中模板会把人格正文填入下方输入框，可继续修改；修改后仍记录来源模板。内置模板只读，可另存为我的模板。">
        <PersonaTemplatePicker
          v-model="personaTemplateId"
          :prompt="prompt"
          role="leader"
          test-id="leader"
          :disabled="props.submitting"
          @apply="applyTemplate"
        />
      </Field>

      <Field label="Leader 人格（Persona）" hint="只对该 leader 生效；固定层（共同提示词、角色提示词、硬规则）由平台只读注入，不在此编辑。保存后下一条消息自动生效。">
        <Textarea
          v-model="prompt"
          data-testid="dialog-prompt-input"
          rows="5"
          placeholder="可从上方模板预填，也可以直接写这套 Leader 的人格；留空则使用默认人格。"
          @input="promptTouched = true"
        />
      </Field>

      <div class="dialog-skills" data-testid="dialog-skills">
        <div class="dialog-skills-head">
          <span class="field-label">Skills</span>
        </div>
        <p v-if="skillsStore.available === false" class="dialog-hint">
          Skills 暂不可用，可稍后补选。
        </p>
        <SkillChecklist
          v-else
          :skills="skillsStore.selectable()"
          :model-value="selectedSkills"
          test-id-prefix="dialog-skill"
          compact
          :on-update="updateSkills"
        />
      </div>
      <p v-if="noOnlineNode" class="dialog-hint" data-testid="dialog-no-online-node">
        当前没有在线的执行节点，无法创建 leader。请先到「设置 → 执行节点」接入或等待节点上线。
      </p>
      <p v-else-if="selectedNodeHasNoRuntime" class="dialog-hint" data-testid="dialog-node-no-runtime">
        所选节点没有上报任何可用 runtime。请选择其他节点，或先在该节点安装 / 登录 runtime 后重新连接。
      </p>
      <p v-else-if="noDetection" class="dialog-hint">
        暂无 runtime 检测结果，仍可先创建 leader。
      </p>
      <p v-else-if="allUnavailable" class="dialog-hint">
        没有可用的 runtime。请先安装并登录任一 runtime，然后在设置页重新检测。
      </p>
      <p v-if="props.error" class="dialog-error" data-testid="dialog-error" role="alert">{{ props.error }}</p>

      <div class="create-actions">
        <Button type="button" :on-click="props.onClose">取消</Button>
        <Button type="submit" variant="solid" data-testid="dialog-submit" :disabled="!canSubmit" :loading="props.submitting">
          {{ props.submitting ? '创建中…' : '创建并启动' }}
        </Button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.dialog-hint { margin: 0; font-size: var(--font-size-sm); color: var(--amber); line-height: var(--line-height-relaxed); }
.dialog-name-row { display: flex; gap: var(--space-1-5); align-items: stretch; }
.dialog-name-row .input { flex: 1; min-width: 0; }
.dialog-name-row :deep(.icon-btn) { width: 38px; height: 38px; flex: 0 0 auto; }
.dialog-skills { display: grid; gap: var(--space-1-5); }
.dialog-skills-head { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-2); flex-wrap: wrap; }
.dialog-error { margin: 0; font-size: var(--font-size-sm); color: var(--red); line-height: var(--line-height-relaxed); }
.dialog-retry { justify-self: start; }
</style>
