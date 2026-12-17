<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { RuntimeInfo } from '../../api/types'
import type { ExecutionNode } from '../../api/nodes'
import { suggestAgentName } from '../../api/agents'
import { useSkillsStore } from '../../stores/skills'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import Icon from '../ui/Icon.vue'
import IconButton from '../ui/IconButton.vue'
import SelectInput from '../ui/SelectInput.vue'
import SkillChecklist from '../ui/SkillChecklist.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'

const props = defineProps<{
  runtimes: RuntimeInfo[]
  nodes?: ExecutionNode[]
  submitting: boolean
  error: string
  onClose: () => void
  onSubmit: (value: { name: string; runtime: string; model?: string; prompt?: string; skills?: string[]; nodeId?: string }) => void
}>()

const onlineNodes = computed(() => (props.nodes ?? []).filter((node) => node.status === 'online'))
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
const DEFAULT_LEADER_PROMPT =
  '汇报先给结论、选择与风险；不确定时先确认目标和验收标准，不要自行扩大范围。'
const prompt = ref(DEFAULT_LEADER_PROMPT)

const available = computed<RuntimeInfo[]>(() => {
  const ready = props.runtimes.filter((runtime) => runtime.state === 'ready')
  return ready.length ? ready : props.runtimes
})
const options = computed<RuntimeInfo[]>(() => (available.value.length ? available.value : FALLBACK_RUNTIMES))
const runtimeId = ref('')

const activeRuntime = computed<RuntimeInfo | undefined>(() => {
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
const modelOptions = computed(() => activeRuntime.value?.models ?? [])
const model = ref('')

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

onMounted(async () => {
  void refreshName(false)
  await skillsStore.load(true)
  // Default-check repo defaultSelected entries until the user changes them.
  if (!skillsTouched.value) selectedSkills.value = [...skillsStore.defaultSelection]
})

const allUnavailable = computed(
  () => props.runtimes.length > 0 && props.runtimes.every((runtime) => runtime.state !== 'ready'),
)
const noDetection = computed(() => props.runtimes.length === 0)
const canSubmit = computed(() => !props.submitting && !allUnavailable.value)

function submit(): void {
  if (!canSubmit.value) return
  props.onSubmit({
    name: name.value.trim(),
    runtime: runtimeValue.value,
    model: model.value.trim() && model.value !== '__default__' ? model.value.trim() : undefined,
    prompt: prompt.value.trim() || undefined,
    ...(selectedSkills.value.length ? { skills: selectedSkills.value } : {}),
    ...(nodeId.value ? { nodeId: nodeId.value } : {}),
  })
}
</script>

<template>
  <div class="create-backdrop" @click.self="props.onClose">
    <form class="create-dialog" data-testid="create-leader-dialog" @submit.prevent="submit">
      <div class="create-dialog-head">
        <div>
          <div class="kicker">LEADER</div>
          <h2>创建 leader</h2>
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
        <SelectInput v-if="modelOptions.length" v-model="model" data-testid="dialog-model-select">
          <option value="__default__">runtime 默认</option>
          <option v-for="item in modelOptions" :key="item" :value="item">{{ item }}</option>
        </SelectInput>
        <TextInput
          v-else
          v-model="model"
          data-testid="dialog-model-input"
          :placeholder="runtimeValue === 'opencode' ? '留空 = 免费模型 opencode/deepseek-v4.1-flash-free' : 'runtime 默认（可留空）'"
          autocomplete="off"
        />
      </Field>

      <Field label="专属 prompt" hint="会写入该 leader 的 system prompt；之后的个人配置仍可修改。">
        <Textarea v-model="prompt" data-testid="dialog-prompt-input" rows="3" placeholder="会写入 system prompt；只对该 leader 生效。" />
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
      <p v-if="noDetection" class="dialog-hint">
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
.dialog-hint { margin: 0; font-size: 11px; color: var(--amber); line-height: 1.6; }
.dialog-name-row { display: flex; gap: var(--space-1-5); align-items: stretch; }
.dialog-name-row .input { flex: 1; min-width: 0; }
.dialog-name-row :deep(.icon-btn) { width: 38px; height: 38px; flex: 0 0 auto; }
.dialog-skills { display: grid; gap: var(--space-1-5); }
.dialog-skills-head { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-2); flex-wrap: wrap; }
.dialog-error { margin: 0; font-size: 11px; color: var(--red); line-height: 1.6; }
</style>
