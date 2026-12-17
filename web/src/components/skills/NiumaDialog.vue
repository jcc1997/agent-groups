<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { Agent, RuntimeInfo, Skill } from '../../api/types'
import type { ExecutionNode } from '../../api/nodes'
import { suggestAgentName } from '../../api/agents'
import type { NiumaFormValue } from '../../lib/leaderView'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import Icon from '../Icon.vue'
import IconButton from '../ui/IconButton.vue'
import SelectInput from '../ui/SelectInput.vue'
import SkillChecklist from '../ui/SkillChecklist.vue'
import Switch from '../ui/Switch.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'

/**
 * Create / configure one niuma (real fields: name, node, runtime, model,
 * prompt, skills, inherit, language, default project). The parent owns the API
 * call so the dialog stays a pure form.
 */
const props = defineProps<{
  mode: 'create' | 'edit'
  member: Agent | null
  leaderId: string
  leaderName?: string
  leaderNodeId?: string
  leaderRuntime?: string
  leaderModel?: string
  nodes: ExecutionNode[]
  runtimes: RuntimeInfo[]
  projects: Array<{ id: string; name: string }>
  skills: Skill[]
  submitting?: boolean
  error?: string
  onClose: () => void
  onSubmit: (value: NiumaFormValue) => void
}>()

const inherited = computed(() => props.member?.inherited ?? {})

const name = ref(props.member?.name ?? '')
const prompt = ref(props.member?.effectiveConfig?.prompt ?? '')
const selectedSkills = ref<string[]>([...(props.member?.effectiveConfig?.skills ?? [])])
const inheritLeaderConfig = ref(props.member?.effectiveConfig?.inheritLeaderConfig ?? true)
const language = ref(props.member?.effectiveConfig?.language ?? props.member?.language ?? '')
const projectId = ref(props.member?.effectiveConfig?.defaultProjectId ?? '')

function runtimeNameOf(id: string | undefined): string {
  if (!id) return ''
  const match = props.runtimes.find((item) => item.id === id || item.name === id)
  return match?.name ?? id
}

/** Normalize a display runtime name ("DSH", "Fake (dev/E2E)") back to its id. */
function runtimeIdOf(value: string | undefined): string {
  if (!value || value === '—') return ''
  const lower = value.toLowerCase()
  const match = props.runtimes.find((item) => item.id === value || item.name === value || item.id === lower)
  return match?.id ?? value
}

const nodeOptions = computed(() => {
  const online = props.nodes.filter((node) => node.status === 'online')
  const current = props.nodes.find((node) => node.id === nodeId.value)
  const list = [...online]
  if (current && !list.some((node) => node.id === current.id)) list.push(current)
  return list
})

const nodeId = ref(
  props.mode === 'edit'
    ? (props.member?.nodeId ?? props.leaderNodeId ?? '')
    : (props.nodes.find((node) => node.status === 'online')?.id ?? props.leaderNodeId ?? ''),
)
const nodeLocked = computed(() => props.mode === 'edit')

const runtimeId = ref(
  runtimeIdOf(props.member?.effectiveConfig?.runtime ?? props.member?.runtime ?? props.leaderRuntime ?? ''),
)

const runtimeChoices = computed(() => {
  const node = nodeOptions.value.find((item) => item.id === nodeId.value)
  const fromNode = (node?.runtimes ?? []).map((runtime) => ({
    id: runtime.id,
    label: runtimeNameOf(runtime.id) || runtime.id,
    version: runtime.version,
    models: runtime.models ?? [],
  }))
  if (fromNode.length) return fromNode
  return props.runtimes.map((runtime) => ({
    id: runtime.id,
    label: runtime.name,
    version: runtime.version,
    models: runtime.models ?? [],
  }))
})

watch(
  runtimeChoices,
  (list) => {
    if (!list.some((item) => item.id === runtimeId.value)) runtimeId.value = list[0]?.id ?? ''
  },
  { immediate: true },
)

const modelOptions = computed(
  () => runtimeChoices.value.find((item) => item.id === runtimeId.value)?.models ?? [],
)
const model = ref(props.member?.effectiveConfig?.model ?? props.member?.model ?? props.leaderModel ?? '')

watch(runtimeId, () => {
  if (modelOptions.value.length && !modelOptions.value.includes(model.value)) model.value = ''
})

watch(nodeId, () => {
  if (nodeLocked.value) return
  const list = runtimeChoices.value
  if (!list.some((item) => item.id === runtimeId.value)) runtimeId.value = list[0]?.id ?? ''
})

const nameRefreshing = ref(false)
async function refreshName(): Promise<void> {
  if (nameRefreshing.value) return
  nameRefreshing.value = true
  try {
    const suggestion = await suggestAgentName()
    if (suggestion.name) name.value = suggestion.name
  } catch {
    // Blank name is still valid: the hub generates one on create.
  } finally {
    nameRefreshing.value = false
  }
}

onMounted(() => {
  if (props.mode === 'create' && !name.value) void refreshName()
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
          />
          <IconButton
            label="重新生成名称"
            data-testid="worker-name-refresh"
            :on-click="refreshName"
          >
            <Icon name="refresh" :size="14" />
          </IconButton>
        </div>
      </Field>

      <Field label="执行节点" :hint="nodeLocked ? '节点已锁定（启动后不可更换）' : '创建后启动时锁定；沿用 leader 节点。'">
        <SelectInput v-model="nodeId" :data-testid="props.mode === 'edit' ? 'niuma-config-node' : 'worker-node-select'" :disabled="nodeLocked || !nodeOptions.length">
          <option v-if="!nodeOptions.length" value="">默认节点（本机）</option>
          <option v-for="node in nodeOptions" :key="node.id" :value="node.id">{{ node.name }} · 在线</option>
        </SelectInput>
      </Field>

      <div class="niuma-runtime-grid">
        <Field label="Runtime">
          <SelectInput v-model="runtimeId" :data-testid="props.mode === 'edit' ? 'niuma-config-runtime' : 'worker-runtime-select'" :disabled="!runtimeChoices.length">
            <option v-if="!runtimeChoices.length" value="">继承 leader</option>
            <option v-for="item in runtimeChoices" :key="item.id" :value="item.id">
              {{ item.label }}{{ item.version ? ` · ${item.version}` : '' }}
            </option>
          </SelectInput>
        </Field>
        <Field label="模型">
          <SelectInput v-if="modelOptions.length" v-model="model" :data-testid="props.mode === 'edit' ? 'niuma-config-model' : 'worker-model-input'">
            <option value="">runtime 默认</option>
            <option v-if="model && !modelOptions.includes(model)" :value="model">{{ model }}</option>
            <option v-for="item in modelOptions" :key="item" :value="item">{{ item }}</option>
          </SelectInput>
          <TextInput
            v-else
            v-model="model"
            :data-testid="props.mode === 'edit' ? 'niuma-config-model' : 'worker-model-input'"
            placeholder="runtime 默认（可留空）"
            autocomplete="off"
          />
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
@media (max-width: 720px) {
  .niuma-runtime-grid { grid-template-columns: 1fr; }
}
</style>
