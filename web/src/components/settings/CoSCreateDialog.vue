<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { suggestAgentName } from '../../api/agents'
import { errorMessage } from '../../api/client'
import { runtimeDisplayName } from '../../api/meta'
import { getSkillManifest } from '../../api/skills'
import type { SkillManifestEntry } from '../../api/skills'
import {
  DEFAULT_COS_NAME,
  cosDefaultsFromManifest,
  cosDefaultsLabel,
  runtimeNeedsProvider,
  settingsRuntimeLabel,
} from '../../lib/settingsView'
import { fixedLayerText } from '../../lib/personaTemplates'
import { useAgentsStore } from '../../stores/agents'
import { useMetaStore } from '../../stores/meta'
import { useCoSStore } from '../../stores/cos'
import { useCosChatStore } from '../../stores/cosChat'
import { useSkillsStore } from '../../stores/skills'
import { useUiStore } from '../../stores/ui'
import Button from '../ui/Button.vue'
import Checkbox from '../ui/Checkbox.vue'

/**
 * One-time cos creation (Settings → CoS / 升级实例补建).
 * Same use case as onboarding 06: POST /cos then POST /agents/{id}/start.
 * The raw agent token returned once is never read or stored here.
 */
const props = defineProps<{
  onClose: () => void
  onNavigate: (path: string) => void
}>()

const meta = useMetaStore()
const skills = useSkillsStore()
const cos = useCoSStore()
const agents = useAgentsStore()
const ui = useUiStore()

const name = ref(DEFAULT_COS_NAME)
const runtimeId = ref('')
const model = ref('')
const provider = ref('')
const prompt = ref('')
const promptTouched = ref(false)
const defaultCoSPersona = computed(
  () => meta.meta?.promptDefaults?.defaultCoSPersona?.trim() || '',
)
const fixed = computed(() => meta.meta?.promptDefaults)
const fixedCommon = computed(() => fixedLayerText('commonPrompt', fixed.value, null))
const fixedCosRole = computed(() => {
  const text = fixedLayerText('rolePrompt', fixed.value, null, 'cos')
  return text && text !== fixedCommon.value ? text : ''
})
const selectedSkills = ref<string[]>([])
const skillsTouched = ref(false)

/** CoS default skills come from `GET /api/v1/skills/manifest` (single backend source). */
const skillManifest = ref<SkillManifestEntry[]>([])
const manifestLoading = ref(false)
const manifestLoaded = ref(false)
const manifestError = ref('')
const cosDefaultSkills = computed(() => cosDefaultsFromManifest(skillManifest.value))
const cosDefaultSkillsLabel = computed(() => cosDefaultsLabel(cosDefaultSkills.value))

async function loadSkillManifest(force = false): Promise<void> {
  if (manifestLoading.value || (manifestLoaded.value && !force)) return
  manifestLoading.value = true
  manifestError.value = ''
  try {
    skillManifest.value = await getSkillManifest()
    manifestLoaded.value = true
  } catch (cause) {
    manifestError.value = errorMessage(cause)
  } finally {
    manifestLoading.value = false
  }
}

const nameRefreshing = ref(false)
const submitting = ref(false)
const starting = ref(false)
const error = ref('')
const startError = ref('')
const created = ref(false)
const createdSummary = ref<{ name: string; runtime: string; model: string; skills: string } | null>(null)
const nameInput = ref<HTMLInputElement | null>(null)

const readyRuntimes = computed(() => meta.runtimes.filter((runtime) => runtime.state === 'ready'))
const checkingRuntimes = computed(
  () => meta.loading || (!meta.loaded && readyRuntimes.value.length === 0 && !meta.error),
)
const runtimeOptions = computed(() => {
  const list = [...readyRuntimes.value]
  if (runtimeId.value && !list.some((item) => item.id === runtimeId.value)) {
    const known = meta.runtimes.find((item) => item.id === runtimeId.value)
    list.push(
      known ?? {
        id: runtimeId.value,
        name: runtimeDisplayName(runtimeId.value),
        state: 'unknown' as const,
        stateRaw: 'unknown',
        models: [],
      },
    )
  }
  return list
})
const selectedRuntime = computed(() => meta.runtimes.find((item) => item.id === runtimeId.value))
const needsProvider = computed(() => runtimeNeedsProvider(runtimeId.value))
const modelChoices = computed(() => {
  const choices = [...(selectedRuntime.value?.models ?? [])]
  const current = model.value.trim()
  if (current && !choices.includes(current)) choices.unshift(current)
  return choices
})
const skillOptions = computed(() => {
  const list = [...skills.skills]
  list.sort((a, b) => {
    const selected = Number(selectedSkills.value.includes(b.id)) - Number(selectedSkills.value.includes(a.id))
    if (selected !== 0) return selected
    const enabled = Number(b.enabled) - Number(a.enabled)
    if (enabled !== 0) return enabled
    return a.name.localeCompare(b.name)
  })
  return list
})
const selectedSkillNames = computed(() => {
  if (!skills.loaded) return [...selectedSkills.value]
  return selectedSkills.value.map((id) => skills.skills.find((skill) => skill.id === id)?.name ?? id)
})
const leaderCount = computed(() =>
  agents.loaded ? agents.agents.filter((agent) => agent.role === 'leader').length : null,
)
const skillsUnavailable = computed(() => skills.available === false || Boolean(skills.error))
const canSubmit = computed(
  () =>
    !submitting.value &&
    !starting.value &&
    Boolean(runtimeId.value) &&
    readyRuntimes.value.length > 0,
)

function applyRuntimeDefaults(id: string): void {
  if (id === 'dsh') {
    const defaults = meta.meta?.dshDefaults
    model.value = defaults?.model || selectedRuntime.value?.models?.[0] || ''
    provider.value = defaults?.provider || ''
    return
  }
  model.value = meta.runtimes.find((runtime) => runtime.id === id)?.models?.[0] || ''
  provider.value = ''
}

function ensureRuntime(): void {
  if (!runtimeId.value || !readyRuntimes.value.some((runtime) => runtime.id === runtimeId.value)) {
    runtimeId.value = readyRuntimes.value[0]?.id ?? ''
  }
  applyRuntimeDefaults(runtimeId.value)
}

watch(readyRuntimes, (list) => {
  if (runtimeId.value && list.some((runtime) => runtime.id === runtimeId.value)) return
  runtimeId.value = list[0]?.id ?? ''
  applyRuntimeDefaults(runtimeId.value)
})
watch(runtimeId, (next, previous) => {
  if (next === previous) return
  applyRuntimeDefaults(next)
})
/** Default CoS skills (prompt-v10): select every enabled default from the repo. */
function selectDefaultCoSSkill(): void {
  selectedSkills.value = cosDefaultSkills.value
    .map((skill) => skill.id)
    .filter((id) => skills.skills.some((item) => item.id === id && item.enabled))
}
const missingDefaultCosSkills = computed(() => {
  if (!skills.loaded || !manifestLoaded.value) return []
  return cosDefaultSkills.value.filter(
    (defaultSkill) => !skills.skills.some((item) => item.id === defaultSkill.id && item.enabled),
  )
})
watch(
  () => [skills.loaded, manifestLoaded.value] as const,
  ([loaded, manifestReady]) => {
    if (!loaded || !manifestReady || skillsTouched.value || created.value) return
    selectDefaultCoSSkill()
  },
)
// Default CoS persona comes from GET /meta.promptDefaults (M9).
watch(
  defaultCoSPersona,
  (value) => {
    if (created.value || promptTouched.value) return
    prompt.value = value
  },
  { immediate: true },
)

function restoreDefaultPrompt(): void {
  if (submitting.value || starting.value) return
  prompt.value = defaultCoSPersona.value
  promptTouched.value = false
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key !== 'Escape') return
  if (submitting.value) return
  event.preventDefault()
  props.onClose()
}

function close(): void {
  if (submitting.value) return
  props.onClose()
}

function setSkill(id: string, checked: boolean): void {
  if (checked) {
    if (!selectedSkills.value.includes(id)) selectedSkills.value = [...selectedSkills.value, id]
  } else {
    selectedSkills.value = selectedSkills.value.filter((item) => item !== id)
  }
}

async function regenerateName(): Promise<void> {
  if (nameRefreshing.value) return
  nameRefreshing.value = true
  try {
    const suggestion = await suggestAgentName()
    if (suggestion.name) name.value = suggestion.name
  } catch (cause) {
    ui.toast(`重新生成名称失败：${errorMessage(cause)}`, 'error')
  } finally {
    nameRefreshing.value = false
  }
}

async function recheckRuntimes(): Promise<void> {
  await meta.load(true)
  if (meta.error) {
    ui.toast(`重新检测失败：${meta.error}`, 'error')
    return
  }
  ensureRuntime()
}

async function retrySkills(): Promise<void> {
  await Promise.all([skills.load(true), loadSkillManifest(true)])
}

async function submit(): Promise<void> {
  if (submitting.value || starting.value || created.value) return
  if (!runtimeId.value || !readyRuntimes.value.length) {
    error.value = '没有可用 runtime，无法创建 CoS。'
    return
  }
  error.value = ''
  startError.value = ''
  submitting.value = true
  const runtimeLabel = selectedRuntime.value?.name || runtimeDisplayName(runtimeId.value)
  const chosenModel = model.value.trim()
  try {
    const outcome = await cos.create({
      name: name.value.trim() || DEFAULT_COS_NAME,
      runtime: runtimeId.value,
      model: chosenModel || undefined,
      provider: needsProvider.value ? provider.value.trim() || undefined : undefined,
      prompt: prompt.value,
      skills: skills.loaded ? [...selectedSkills.value] : undefined,
    })
    if (outcome.error || !outcome.result) {
      error.value = outcome.error || '创建 CoS 失败，请重试。'
      return
    }
    created.value = true
    createdSummary.value = {
      name: outcome.result.agent?.name || name.value.trim() || DEFAULT_COS_NAME,
      runtime: runtimeLabel,
      model: outcome.result.agent?.model || chosenModel || 'runtime 默认',
      skills: selectedSkillNames.value.join('、') || '无',
    }
    ui.toast('CoS 已创建')
    await attemptStart()
  } catch (cause) {
    error.value = errorMessage(cause) || '创建 CoS 失败，请重试。'
  } finally {
    submitting.value = false
  }
}

async function attemptStart(): Promise<void> {
  if (starting.value) return
  starting.value = true
  startError.value = ''
  try {
    const outcome = await cos.start()
    if (outcome.error) {
      startError.value = outcome.error
      ui.toast(`启动失败：${outcome.error}`, 'error')
      return
    }
    ui.toast('CoS 已启动')
    void agents.load()
  } catch (cause) {
    startError.value = errorMessage(cause)
    ui.toast(`启动失败：${startError.value}`, 'error')
  } finally {
    starting.value = false
  }
}

function enterCoSChat(): void {
  useCosChatStore().setOpen(true)
  props.onClose()
  props.onNavigate('/rooms')
}

onMounted(async () => {
  window.addEventListener('keydown', onKeydown)
  await Promise.allSettled([meta.load(), skills.load(), agents.load(), loadSkillManifest()])
  ensureRuntime()
  if (skills.loaded && manifestLoaded.value && !skillsTouched.value) selectDefaultCoSSkill()
  await nextTick()
  nameInput.value?.focus()
  nameInput.value?.select()
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div class="create-backdrop" @click.self="close">
    <form
      class="create-dialog cos-create-dialog"
      role="dialog"
      aria-modal="true"
      aria-label="创建 CoS"
      data-testid="cos-create-dialog"
      @submit.prevent="submit"
    >
      <div class="create-dialog-head">
        <div>
          <h2>{{ created ? 'CoS 已创建' : '创建 CoS' }}</h2>
        </div>
        <button type="button" class="create-close" aria-label="关闭" :disabled="submitting" @click="close">×</button>
      </div>

      <template v-if="created && createdSummary">
        <div class="cos-created" data-testid="cos-create-done">
          <p class="cos-created-line">
            {{ createdSummary.name }} · CoS · {{ createdSummary.runtime }} / {{ createdSummary.model }}
          </p>
          <p class="cos-created-line">已建立老板房</p>
          <p v-if="leaderCount !== null" class="cos-created-line">已加入 {{ leaderCount }} 个已有 leader 房间</p>
          <p class="cos-created-line">Skills：{{ createdSummary.skills }}</p>
        </div>

        <p v-if="startError" class="cos-create-error" role="alert" data-testid="cos-create-start-error">
          启动失败：{{ startError }}
          <button type="button" class="settings-text-btn" :disabled="starting" @click="attemptStart">
            {{ starting ? '启动中…' : '重试启动' }}
          </button>
        </p>
        <p v-else-if="starting" class="cos-create-note" role="status">正在启动 CoS…</p>

        <div class="create-actions">
          <Button type="button" :on-click="close">关闭</Button>
          <Button type="button" variant="solid" data-testid="cos-create-enter" :on-click="enterCoSChat">进入老板房</Button>
        </div>
      </template>

      <template v-else-if="checkingRuntimes">
        <p class="cos-create-note" role="status">正在检测 runtime…</p>
        <div class="create-actions">
          <Button type="button" :on-click="close">取消</Button>
        </div>
      </template>

      <template v-else-if="!readyRuntimes.length">
        <div class="cos-create-blocked" data-testid="cos-create-no-runtime">
          <p>没有可用 runtime，无法创建 CoS。</p>
          <p class="cos-create-note">在 04 执行节点接入节点，或安装 runtime 后重新检测。</p>
        </div>
        <div class="create-actions">
          <Button type="button" :on-click="close">取消</Button>
          <Button type="button" :loading="meta.loading" data-testid="cos-create-recheck" :on-click="recheckRuntimes">重新检测</Button>
        </div>
      </template>

      <template v-else>
        <div class="field">
          <label class="field-label" for="cos-create-name">名称</label>
          <span class="cos-name-row">
            <input
              id="cos-create-name"
              ref="nameInput"
              v-model="name"
              class="input"
              data-testid="cos-create-name"
              maxlength="120"
              placeholder="Old Humpy"
              autocomplete="off"
            />
            <Button
              size="sm"
              variant="quiet"
              data-testid="cos-create-name-refresh"
              :loading="nameRefreshing"
              :on-click="regenerateName"
            >重新生成</Button>
          </span>
        </div>

        <div class="form-grid" :class="{ 'cos-create-grid--three': needsProvider }">
          <label class="field">
            <span class="field-label">Runtime</span>
            <select v-model="runtimeId" class="select" data-testid="cos-create-runtime">
              <option v-for="runtime in runtimeOptions" :key="runtime.id" :value="runtime.id">
                {{ settingsRuntimeLabel(runtime) }}
              </option>
            </select>
          </label>
          <label class="field">
            <span class="field-label">Model</span>
            <select v-if="modelChoices.length" v-model="model" class="select" data-testid="cos-create-model">
              <option value="">runtime 默认</option>
              <option v-for="choice in modelChoices" :key="choice" :value="choice">{{ choice }}</option>
            </select>
            <input
              v-else
              v-model="model"
              class="input"
              data-testid="cos-create-model"
              :placeholder="runtimeId === 'opencode' ? '留空 = 免费 opencode/deepseek-v4.1-flash-free' : 'runtime 默认'"
              autocomplete="off"
            />
          </label>
          <label v-if="needsProvider" class="field">
            <span class="field-label">Provider</span>
            <input
              v-model="provider"
              class="input"
              data-testid="cos-create-provider"
              placeholder="runtime 默认"
              autocomplete="off"
            />
          </label>
        </div>

        <div class="field">
          <div class="cos-prompt-head">
            <label class="field-label" for="cos-create-prompt">Persona</label>
            <button
              type="button"
              class="settings-text-btn"
              data-testid="cos-create-prompt-restore-default"
              :disabled="!defaultCoSPersona || prompt === defaultCoSPersona"
              @click="restoreDefaultPrompt"
            >恢复默认人格</button>
          </div>
          <textarea
            id="cos-create-prompt"
            v-model="prompt"
            class="textarea"
            rows="6"
            data-testid="cos-create-prompt"
            aria-label="Persona"
            placeholder="默认填入平台 CoS 人格；可继续修改。"
            @input="promptTouched = true"
          ></textarea>
          <p class="cos-create-note">
            Chief of Staff 定位：帮 boss 使用 Hub、按指示传话与整理文书；无决定权。固定层（共同提示词、CoS 角色提示词、硬规则）由平台只读注入，不在此编辑。
          </p>
        </div>
        <details class="cos-fixed-layers ui-collapse" data-testid="cos-create-fixed-layers">
          <summary>查看固定层（只读）</summary>
          <div class="cos-fixed-layer"><b>共同提示词</b><p data-testid="cos-create-fixed-common">{{ fixedCommon || '—' }}</p></div>
          <div v-if="fixedCosRole" class="cos-fixed-layer"><b>CoS 角色提示词</b><p data-testid="cos-create-fixed-role">{{ fixedCosRole }}</p></div>
          <div class="cos-fixed-layer"><b>硬规则</b><p data-testid="cos-create-fixed-hardrules">{{ fixed?.hardRules || '—' }}</p></div>
        </details>

        <div class="field">
          <span class="field-label">Skills</span>
          <p v-if="skillsUnavailable" class="cos-skill-error" role="alert">
            Skills 仓库读取失败。{{ skills.error || '' }}
            <button type="button" class="settings-text-btn" @click="retrySkills">重试</button>
          </p>
          <p v-else-if="skills.loading && !skills.loaded" class="cos-create-note">正在读取 Skills 仓库…</p>
          <div v-else-if="skillOptions.length" class="skill-cfg-list cos-skill-list" data-testid="cos-create-skills">
            <label
              v-for="skill in skillOptions"
              :key="skill.id"
              class="skill-cfg-row"
              :class="{ disabled: !skill.enabled }"
            >
              <Checkbox
                :model-value="selectedSkills.includes(skill.id)"
                :disabled="!skill.enabled"
                :data-testid="`cos-create-skill-${skill.id}`"
                :aria-label="skill.name"
                @update:model-value="(checked: boolean) => setSkill(skill.id, checked)"
              />
              <span class="skill-picker-copy">
                <span class="skill-picker-name">{{ skill.name }}<span class="skill-picker-tag">{{ skill.id }}</span></span>
                <span v-if="skill.description" class="skill-picker-desc">{{ skill.description }}</span>
              </span>
            </label>
          </div>
          <p v-else-if="skills.loaded" class="cos-create-note">仓库里还没有 skill。</p>
          <p v-if="skills.loaded && missingDefaultCosSkills.length" class="cos-inline-warn" role="status" data-testid="cos-create-default-skill-warning">
            仓库中未全部启用 {{ cosDefaultSkills.length }} 个 CoS 默认 skill：{{ cosDefaultSkillsLabel }}；缺失或禁用的项不会预先勾选，可勾选其它 skill 或稍后启用。
          </p>
          <p v-if="manifestError" class="cos-inline-warn" role="status" data-testid="cos-create-default-skill-error">
            CoS 默认 skill 清单读取失败：{{ manifestError }}
            <button type="button" class="settings-text-btn" @click="loadSkillManifest(true)">重试</button>
          </p>
        </div>

        <p v-if="error" class="cos-create-error" role="alert" data-testid="cos-create-error">
          创建 CoS 失败：{{ error }}
          <button type="button" class="settings-text-btn" :disabled="submitting" @click="submit">重试</button>
        </p>

        <div class="create-actions">
          <Button type="button" :disabled="submitting" :on-click="close">取消</Button>
          <Button
            type="submit"
            variant="solid"
            data-testid="cos-create-submit"
            :disabled="!canSubmit"
            :loading="submitting"
          >{{ submitting ? '正在创建…' : '创建 CoS' }}</Button>
        </div>
      </template>
    </form>
  </div>
</template>

<style scoped>
.cos-create-dialog {
  width: min(560px, 100%);
  max-height: calc(100vh - var(--space-8));
  overflow: auto;
  gap: var(--space-3-5);
}
.cos-create-dialog .form-grid {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}
.cos-create-dialog .form-grid.cos-create-grid--three {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}
.cos-create-note {
  margin: 0;
  font-size: var(--font-size-sm);
  line-height: var(--line-height-relaxed);
  color: var(--muted);
}
.cos-create-blocked {
  display: grid;
  gap: var(--space-1-5);
  border: 1px dashed var(--hair-strong);
  border-radius: var(--radius-lg);
  background: var(--sheet-2);
  padding: var(--space-3);
  font-size: var(--font-size-md);
  line-height: var(--line-height-1-65);
  color: var(--ink-2);
}
.cos-create-blocked p {
  margin: 0;
}
.cos-create-error {
  margin: 0;
  font-size: var(--font-size-sm);
  line-height: var(--line-height-relaxed);
  color: var(--red);
}
.cos-created {
  display: grid;
  gap: var(--space-1);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet-2);
  padding: var(--space-3);
}
.cos-created-line {
  margin: 0;
  font-size: var(--font-size-md);
  line-height: var(--line-height-1-65);
  color: var(--ink-2);
  overflow-wrap: anywhere;
}
.cos-created-line:first-child {
  font-weight: var(--font-weight-semibold);
  color: var(--ink);
}
.cos-skill-list {
  max-height: 180px;
}
.cos-skill-error {
  margin: 0;
  font-size: var(--font-size-sm);
  line-height: var(--line-height-relaxed);
  color: var(--red);
}
.cos-prompt-head { display: flex; align-items: center; justify-content: space-between; gap: var(--space-2); flex-wrap: wrap; margin-bottom: var(--space-1); }
.cos-fixed-layers { border: 1px solid var(--hair); border-radius: var(--radius-md); background: var(--sheet-2); padding: var(--space-2-5) var(--space-3); font-size: var(--font-size-sm); line-height: var(--line-height-relaxed); color: var(--ink-2); }
.cos-fixed-layers > summary { cursor: pointer; font-weight: var(--font-weight-medium); color: var(--ink); }
.cos-fixed-layer { margin-top: var(--space-2); }
.cos-fixed-layer b { display: block; font-size: var(--font-size-11-5); }
.cos-fixed-layer p { margin: var(--space-0-5) 0 0; white-space: pre-wrap; overflow-wrap: anywhere; }
@media (max-width: 720px) {
  .cos-create-dialog .form-grid,
  .cos-create-dialog .form-grid.cos-create-grid--three {
    grid-template-columns: 1fr;
  }
  .cos-skill-list {
    max-height: 160px;
  }
}
</style>
