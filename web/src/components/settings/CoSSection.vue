<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { suggestAgentName } from '../../api/agents'
import { errorMessage } from '../../api/client'
import { runtimeDisplayName } from '../../api/meta'
import { fixedLayerText } from '../../lib/personaTemplates'
import {
  DEFAULT_COS_NAME,
  DEFAULT_COS_SKILLS,
  DEFAULT_COS_SKILLS_LABEL,
  runtimeNeedsProvider,
  sameStringSet,
  cosIsRunning,
  cosStatusMeta,
  settingsRuntimeId,
  settingsRuntimeLabel,
} from '../../lib/settingsView'
import { useAgentsStore } from '../../stores/agents'
import { useMetaStore } from '../../stores/meta'
import { useCoSStore } from '../../stores/cos'
import { useSitesStore } from '../../stores/sites'
import { useSkillsStore } from '../../stores/skills'
import { useUiStore } from '../../stores/ui'
import Avatar from '../ui/Avatar.vue'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import Icon from '../ui/Icon.vue'
import Skeleton from '../ui/Skeleton.vue'
import Tag from '../ui/Tag.vue'
import CoSCreateDialog from './CoSCreateDialog.vue'

/**
 * Settings → 02 CoS.
 * One global singleton backed by GET/POST /cos + PATCH /agents/{id}/config
 * + start/stop/restart/reset-session. No delete, no second instance, no site
 * editing; the only site rendering is the read-only identity chip (boss site,
 * same store as the topbar pill).
 */
const props = defineProps<{
  onNavigate: (path: string) => void
  /** Reports unsaved section edits so SettingsPage can guard leaving. */
  onDirtyChange?: (dirty: boolean) => void
}>()

const meta = useMetaStore()
const cos = useCoSStore()
const sites = useSitesStore()
const skills = useSkillsStore()
const agents = useAgentsStore()
const ui = useUiStore()

interface CoSDraft {
  name: string
  runtimeId: string
  model: string
  provider: string
  prompt: string
  skills: string[]
}

const draft = reactive<CoSDraft>({
  name: '',
  runtimeId: '',
  model: '',
  provider: '',
  prompt: '',
  skills: [],
})

/** Default CoS persona from GET /meta.promptDefaults (M9); no local copy. */
const defaultCoSPersona = computed(
  () => meta.meta?.promptDefaults?.defaultCoSPersona?.trim() || '',
)

const fixed = computed(() => meta.meta?.promptDefaults)
const fixedCommon = computed(() => fixedLayerText('commonPrompt', fixed.value, null))
const fixedCosRole = computed(() => {
  const text = fixedLayerText('rolePrompt', fixed.value, null, 'cos')
  // Old fixtures only have the legacy common aliases; never show them twice.
  return text && text !== fixedCommon.value ? text : ''
})

/** Fill the textarea with the platform default persona (does not save by itself). */
function restoreDefaultPrompt(): void {
  if (busy.value) return
  draft.prompt = defaultCoSPersona.value
  clearMessages()
}
const baseline = ref<CoSDraft | null>(null)
const createOpen = ref(false)
const nameRefreshing = ref(false)
const stopping = ref(false)
const resetArmed = ref(false)
const feedback = ref('')
const saveError = ref('')
const actionError = ref('')
const retryAction = ref<(() => void) | null>(null)

let forceDraftSync = false
let feedbackTimer = 0
let resetTimer = 0

const statusMeta = computed(() => cosStatusMeta(cos.agent?.status, cos.agent?.statusRaw))
const running = computed(() => cosIsRunning(statusMeta.value))
const busy = computed(
  () =>
    cos.loading ||
    cos.saving ||
    cos.starting ||
    cos.restarting ||
    cos.resetting ||
    stopping.value,
)
const displayName = computed(
  () => draft.name.trim() || baseline.value?.name || cos.name || DEFAULT_COS_NAME,
)

function workspaceFromRecord(info: NonNullable<typeof cos.info>): string {
  const agent = info.agent
  const direct = agent.workspaceBinding?.path || agent.workspace
  if (direct) return direct
  const config = info.config ?? {}
  for (const key of ['workspace', 'workspaceDir', 'workspace_dir']) {
    const value = config[key]
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  const eff = info.effectiveConfig as unknown as Record<string, unknown> | undefined
  for (const key of ['workspace', 'workspaceDir', 'workspace_dir']) {
    const value = eff?.[key]
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return ''
}

const cosWorkspace = computed(() => (cos.info ? workspaceFromRecord(cos.info) : ''))
const cosKnowledgePath = computed(() => {
  const id = cos.info?.agent?.id
  return id ? `knowledge/agents/${id}/` : ''
})
const cosSpaceRoom = computed(() => {
  const info = cos.info
  if (!info) return ''
  return info.currentRoom?.title || info.currentRoom?.id || info.currentRoomId || info.roomId || ''
})
const cosSpaceNode = computed(() => cos.info?.agent?.nodeId || '')
const cosWorkspaceMissingNote = computed(() =>
  cos.info && !cosWorkspace.value
    ? '接口没有返回 workspace / workspaceDir 路径；工作目录由执行节点本地管理。'
    : '',
)

/** Snapshot of what the hub reports as saved (defaults folded in for stable diffs). */
function savedSnapshot(): CoSDraft | null {
  const info = cos.info
  if (!info) return null
  const agent = info.agent
  const rawConfig = info.config ?? {}
  const runtimeId = settingsRuntimeId(agent.runtime, meta.runtimes)
  const isDsh = runtimeId === 'dsh'
  const configModel = typeof rawConfig.model === 'string' ? rawConfig.model : ''
  const configProvider = typeof rawConfig.provider === 'string' ? rawConfig.provider : ''
  return {
    name: agent.name || DEFAULT_COS_NAME,
    runtimeId,
    model: agent.model || configModel || (isDsh ? meta.meta?.dshDefaults?.model || '' : ''),
    provider:
      info.effectiveConfig?.provider ||
      configProvider ||
      (isDsh ? meta.meta?.dshDefaults?.provider || '' : ''),
    prompt: info.prompt || defaultCoSPersona.value || '',
    skills: [...(info.skills ?? [])],
  }
}

const saved = computed<CoSDraft | null>(() => savedSnapshot())
const savedKey = computed(() => JSON.stringify(saved.value ?? null))

function draftValue(): CoSDraft {
  return {
    name: draft.name.trim() || baseline.value?.name || DEFAULT_COS_NAME,
    runtimeId: draft.runtimeId,
    model: draft.model.trim(),
    provider: draft.provider.trim(),
    prompt: draft.prompt,
    skills: [...draft.skills],
  }
}

function sameDraft(a: CoSDraft, b: CoSDraft): boolean {
  return (
    a.name === b.name &&
    a.runtimeId === b.runtimeId &&
    a.model === b.model &&
    a.provider === b.provider &&
    a.prompt === b.prompt &&
    sameStringSet(a.skills, b.skills)
  )
}

function applyDraft(value: CoSDraft): void {
  draft.name = value.name
  draft.runtimeId = value.runtimeId
  draft.model = value.model
  draft.provider = value.provider
  draft.prompt = value.prompt
  draft.skills = [...value.skills]
}

/** Adopt the hub state unless the boss has unsaved edits (or a save just landed). */
function syncDraft(force = false): void {
  const next = saved.value
  if (!next) {
    baseline.value = null
    return
  }
  const previous = baseline.value
  baseline.value = next
  if (force || !previous || sameDraft(draftValue(), previous)) applyDraft(next)
}

watch(savedKey, () => {
  const next = saved.value
  if (!next) {
    baseline.value = null
    return
  }
  const previous = baseline.value
  baseline.value = next
  if (!previous || forceDraftSync || sameDraft(draftValue(), previous)) applyDraft(next)
})

const cosDirty = computed(() => {
  const base = baseline.value
  if (!base) return false
  return !sameDraft(draftValue(), base)
})
watch(
  cosDirty,
  (value) => props.onDirtyChange?.(value),
  { immediate: true },
)
const switchingRuntime = computed(() => Boolean(baseline.value && draft.runtimeId !== baseline.value.runtimeId))

const readyRuntimes = computed(() => meta.runtimes.filter((runtime) => runtime.state === 'ready'))
const hasReadyRuntime = computed(() => readyRuntimes.value.length > 0)
const runtimeOptions = computed(() => {
  const list = [...readyRuntimes.value]
  const ids = new Set(list.map((runtime) => runtime.id))
  const add = (id: string | undefined): void => {
    if (!id || ids.has(id)) return
    const known = meta.runtimes.find((runtime) => runtime.id === id)
    list.push(
      known ?? {
        id,
        name: runtimeDisplayName(id),
        state: 'unknown' as const,
        stateRaw: 'unknown',
        models: [],
      },
    )
    ids.add(id)
  }
  add(baseline.value?.runtimeId)
  add(draft.runtimeId)
  return list
})
const selectedRuntime = computed(() => meta.runtimes.find((runtime) => runtime.id === draft.runtimeId))
const needsProvider = computed(() => runtimeNeedsProvider(draft.runtimeId))
const hasModelOptions = computed(() => Boolean(selectedRuntime.value?.models?.length))
const modelChoices = computed(() => {
  const choices = [...(selectedRuntime.value?.models ?? [])]
  const current = draft.model.trim()
  if (current && !choices.includes(current)) choices.unshift(current)
  return choices
})

const skillOptions = computed(() => {
  const list = [...skills.skills]
  list.sort((a, b) => {
    const selected = Number(draft.skills.includes(b.id)) - Number(draft.skills.includes(a.id))
    if (selected !== 0) return selected
    const enabled = Number(b.enabled) - Number(a.enabled)
    if (enabled !== 0) return enabled
    return a.name.localeCompare(b.name)
  })
  return list
})
const skillsError = computed(() => skills.available === false || Boolean(skills.error))
/** Prompt-v10 CoS default skills: warn unless all five are enabled in the repo. */
const defaultSkillEnabled = computed(() =>
  DEFAULT_COS_SKILLS.every((defaultSkill) =>
    skills.skills.some((skill) => skill.id === defaultSkill.id && skill.enabled),
  ),
)
const defaultSkillWarning = computed(() => skills.loaded && !defaultSkillEnabled.value)

function onRuntimeChange(event: Event): void {
  draft.runtimeId = (event.target as HTMLSelectElement).value
  if (draft.runtimeId === 'dsh') {
    const defaults = meta.meta?.dshDefaults
    if (!draft.model.trim()) draft.model = defaults?.model || ''
    if (!draft.provider.trim()) draft.provider = defaults?.provider || ''
  }
}

function toggleSkill(id: string): void {
  if (draft.skills.includes(id)) draft.skills = draft.skills.filter((item) => item !== id)
  else draft.skills = [...draft.skills, id]
}

function openSkillsRepo(): void {
  props.onNavigate('/settings/skills')
}

async function retrySkills(): Promise<void> {
  await skills.load(true)
}

function flash(message: string): void {
  feedback.value = message
  window.clearTimeout(feedbackTimer)
  feedbackTimer = window.setTimeout(() => {
    if (feedback.value === message) feedback.value = ''
  }, 5000)
}

function clearMessages(): void {
  window.clearTimeout(feedbackTimer)
  feedback.value = ''
  saveError.value = ''
  actionError.value = ''
  retryAction.value = null
}

function openCreate(): void {
  createOpen.value = true
}

function closeCreate(): void {
  createOpen.value = false
}

async function retryLoad(): Promise<void> {
  await cos.load(true)
}

async function regenerateName(): Promise<void> {
  if (nameRefreshing.value) return
  nameRefreshing.value = true
  try {
    const suggestion = await suggestAgentName()
    if (suggestion.name) draft.name = suggestion.name
  } catch (cause) {
    ui.toast(`重新生成名称失败：${errorMessage(cause)}`, 'error')
  } finally {
    nameRefreshing.value = false
  }
}

async function recheckRuntimes(): Promise<void> {
  await meta.load(true)
  if (meta.error) ui.toast(`重新检测失败：${meta.error}`, 'error')
  else ui.toast('已重新检测 runtime')
}

async function saveCoS(): Promise<void> {
  if (busy.value) return
  const base = baseline.value
  if (!base) return
  clearMessages()
  if (!hasReadyRuntime.value) {
    saveError.value = '没有可用 runtime，无法保存配置。'
    return
  }
  const next = draftValue()
  const patch: Record<string, unknown> = {}
  if (next.name !== base.name) patch.name = next.name
  if (next.runtimeId !== base.runtimeId) patch.runtime = next.runtimeId
  if (next.model !== base.model) patch.model = next.model
  if (needsProvider.value && next.provider !== base.provider) patch.provider = next.provider
  if (next.prompt !== base.prompt) patch.prompt = next.prompt
  if (!sameStringSet(next.skills, base.skills)) patch.skills = [...next.skills]
  const runtimeSwitched = next.runtimeId !== base.runtimeId
  if (!Object.keys(patch).length) {
    flash('已保存。')
    ui.toast('已保存')
    return
  }
  forceDraftSync = true
  try {
    const outcome = await cos.save(patch)
    if (outcome.error) {
      saveError.value = outcome.error
      ui.toast(`保存失败：${outcome.error}`, 'error')
      return
    }
    syncDraft(true)
    flash(runtimeSwitched ? '已保存；runtime 已切换，将开启新 session。' : '已保存。')
    ui.toast('已保存')
    void agents.load()
  } catch (cause) {
    saveError.value = errorMessage(cause)
    ui.toast(`保存失败：${saveError.value}`, 'error')
  } finally {
    forceDraftSync = false
  }
}

async function startCoS(): Promise<void> {
  if (busy.value || !cos.id) return
  clearMessages()
  try {
    const outcome = await cos.start()
    if (outcome.error) {
      actionError.value = `启动失败：${outcome.error}`
      retryAction.value = startCoS
      ui.toast(actionError.value, 'error')
      return
    }
    flash('CoS 已启动。')
    ui.toast('CoS 已启动')
    void agents.load(true)
  } catch (cause) {
    actionError.value = `启动失败：${errorMessage(cause)}`
    retryAction.value = startCoS
    ui.toast(actionError.value, 'error')
  }
}

async function stopCoS(): Promise<void> {
  if (busy.value || !cos.id) return
  clearMessages()
  stopping.value = true
  try {
    const outcome = await cos.stop()
    if (outcome.error) {
      actionError.value = `停止失败：${outcome.error}`
      retryAction.value = stopCoS
      ui.toast(actionError.value, 'error')
      return
    }
    flash('CoS 已停止。')
    ui.toast('CoS 已停止')
    void agents.load(true)
  } catch (cause) {
    actionError.value = `停止失败：${errorMessage(cause)}`
    retryAction.value = stopCoS
    ui.toast(actionError.value, 'error')
  } finally {
    stopping.value = false
  }
}

function toggleStatus(): void {
  if (running.value) void stopCoS()
  else void startCoS()
}

async function restartCoS(): Promise<void> {
  if (busy.value || !cos.id) return
  clearMessages()
  try {
    const outcome = await cos.restart()
    if (outcome.error) {
      actionError.value = `重启失败：${outcome.error}`
      retryAction.value = restartCoS
      ui.toast(actionError.value, 'error')
      return
    }
    flash('CoS 已重启。')
    ui.toast('CoS 已重启')
    void agents.load(true)
  } catch (cause) {
    actionError.value = `重启失败：${errorMessage(cause)}`
    retryAction.value = restartCoS
    ui.toast(actionError.value, 'error')
  }
}

async function confirmReset(): Promise<void> {
  if (busy.value || !cos.id) return
  resetArmed.value = false
  window.clearTimeout(resetTimer)
  clearMessages()
  try {
    const outcome = await cos.resetSession()
    if (outcome.error) {
      actionError.value = `重置失败：${outcome.error}`
      retryAction.value = confirmReset
      ui.toast(actionError.value, 'error')
      return
    }
    flash('会话已重置。')
    ui.toast('会话已重置')
  } catch (cause) {
    actionError.value = `重置失败：${errorMessage(cause)}`
    retryAction.value = confirmReset
    ui.toast(actionError.value, 'error')
  }
}

function onResetClick(): void {
  if (busy.value) return
  if (!resetArmed.value) {
    resetArmed.value = true
    window.clearTimeout(resetTimer)
    resetTimer = window.setTimeout(() => {
      resetArmed.value = false
    }, 4000)
    return
  }
  void confirmReset()
}

onMounted(() => {
  void skills.load()
  void sites.load()
  syncDraft()
})

onBeforeUnmount(() => {
  window.clearTimeout(feedbackTimer)
  window.clearTimeout(resetTimer)
})
</script>

<template>
  <div class="cos-settings-wrap">
    <Skeleton
      v-if="cos.loading && !cos.info && !cos.loaded"
      variant="card"
      :count="2"
      test-id="cos-loading"
    />

    <div v-else-if="cos.error && !cos.info" class="settings-error" role="alert" data-testid="cos-load-error">
      读取 CoS 失败：{{ cos.error }}
      <button type="button" class="settings-text-btn" @click="retryLoad">重试</button>
    </div>

    <EmptyState
      v-else-if="!cos.info"
      title="还没有 CoS"
      description="CoS 帮你使用 Hub、按你的指示传话与整理文书；创建后会有一个老板房，可以直接给它下指示。"
      data-testid="cos-empty"
    >
      <Button size="sm" variant="solid" data-testid="cos-create" :on-click="openCreate">创建 CoS</Button>
    </EmptyState>

    <div v-else class="set-body cos-settings">
      <div class="cos-identity" data-testid="cos-identity">
        <span class="cos-identity-avatar"><Avatar :name="displayName" seed="cos" /></span>
        <div class="cos-identity-meta">
          <span class="cos-identity-name">{{ displayName }}</span>
          <Tag
            class="cos-status-tag"
            :class="`tone-${statusMeta.tone}`"
            data-testid="cos-status"
            :data-status="statusMeta.key"
          ><span class="dot" aria-hidden="true"></span>{{ statusMeta.label }}</Tag>
          <span class="cos-site-chip mono" data-testid="cos-site" :title="sites.bossSiteText">
            <Icon name="site" :size="12" /> {{ sites.bossSiteText }}
          </span>
        </div>
      </div>

      <div class="cos-space-block" data-testid="cos-space">
        <div class="cos-space-head">
          <span class="field-label">它自己的空间</span>
          <span class="cos-space-hint">Boss 与 CoS 的空间位置</span>
        </div>
        <div class="cos-space-grid">
          <div class="cos-space-item">
            <span class="cos-space-k">工作空间（workspace）</span>
            <span class="cos-space-v mono" data-testid="cos-workspace">{{ cosWorkspace || '—' }}</span>
          </div>
          <div class="cos-space-item">
            <span class="cos-space-k">知识空间</span>
            <span class="cos-space-v mono" data-testid="cos-knowledge">{{ cosKnowledgePath || '—' }}</span>
          </div>
          <div class="cos-space-item">
            <span class="cos-space-k">当前房间</span>
            <span class="cos-space-v mono" data-testid="cos-space-room">{{ cosSpaceRoom || '—' }}</span>
          </div>
          <div class="cos-space-item">
            <span class="cos-space-k">执行节点</span>
            <span class="cos-space-v mono" data-testid="cos-space-node">{{ cosSpaceNode || '—' }}</span>
          </div>
        </div>
        <p v-if="cosWorkspaceMissingNote" class="set-hint" data-testid="cos-workspace-note">
          {{ cosWorkspaceMissingNote }}
        </p>
      </div>

      <p v-if="cos.error" class="cos-inline-error" role="alert" data-testid="cos-refresh-error">
        刷新状态失败：{{ cos.error }}
        <button type="button" class="settings-text-btn" @click="retryLoad">重试</button>
      </p>

      <div class="field cos-name-field">
        <label class="field-label" for="cos-name">名称</label>
        <span class="cos-name-row">
          <input
            id="cos-name"
            v-model="draft.name"
            class="input"
            data-testid="cos-name"
            maxlength="120"
            placeholder="Old Humpy"
            autocomplete="off"
          />
          <Button
            size="sm"
            variant="quiet"
            data-testid="cos-name-refresh"
            :loading="nameRefreshing"
            :on-click="regenerateName"
          >重新生成</Button>
        </span>
      </div>

      <div class="form-grid cos-form-grid" :class="{ 'cos-form-grid--three': needsProvider }">
        <label class="field">
          <span class="field-label">Runtime</span>
          <select
            class="select"
            data-testid="cos-runtime"
            :value="draft.runtimeId"
            :disabled="busy"
            @change="onRuntimeChange"
          >
            <option v-for="runtime in runtimeOptions" :key="runtime.id" :value="runtime.id">
              {{ settingsRuntimeLabel(runtime) }}
            </option>
          </select>
        </label>
        <label class="field">
          <span class="field-label">Model</span>
          <select
            v-if="hasModelOptions"
            v-model="draft.model"
            class="select"
            data-testid="cos-model"
            :disabled="busy"
          >
            <option value="">runtime 默认</option>
            <option v-for="choice in modelChoices" :key="choice" :value="choice">{{ choice }}</option>
          </select>
          <input
            v-else
            v-model="draft.model"
            class="input"
            data-testid="cos-model"
            :placeholder="draft.runtimeId === 'opencode' ? '留空 = 免费 opencode/deepseek-v4.1-flash-free' : 'runtime 默认'"
            autocomplete="off"
            :disabled="busy"
          />
        </label>
        <label v-if="needsProvider" class="field">
          <span class="field-label">Provider</span>
          <input
            v-model="draft.provider"
            class="input"
            data-testid="cos-provider"
            placeholder="runtime 默认"
            autocomplete="off"
            :disabled="busy"
          />
        </label>
      </div>

      <p v-if="switchingRuntime" class="cos-inline-warn" role="status" data-testid="cos-runtime-warning">
        切换 runtime 会重启并开启新 session；旧 session 不能跨 runtime 恢复。
      </p>

      <div class="cos-prompt-field">
        <div class="cos-prompt-head">
          <label class="field-label" for="cos-prompt">CoS 人格（Persona）</label>
          <button
            type="button"
            class="settings-text-btn"
            data-testid="cos-prompt-restore-default"
            :disabled="busy || !defaultCoSPersona || draft.prompt === defaultCoSPersona"
            @click="restoreDefaultPrompt"
          >恢复默认人格</button>
        </div>
        <textarea
          id="cos-prompt"
          v-model="draft.prompt"
          class="textarea"
          rows="6"
          data-testid="cos-prompt"
          aria-label="CoS 人格（Persona）"
          placeholder="默认填入平台 CoS 人格；可继续修改。"
          :disabled="busy"
        ></textarea>
        <p class="set-hint cos-save-hint">
          助理 / 文书定位：帮 boss 使用 Hub、按指示传话与整理文书；无决定权。固定层（共同提示词、CoS 角色提示词、硬规则）由平台只读注入，不在此编辑。
        </p>
      </div>
      <details class="cos-fixed-layers" data-testid="cos-fixed-layers">
        <summary>查看固定层（只读）</summary>
        <div class="cos-fixed-layer">
          <b>共同提示词</b>
          <p data-testid="cos-fixed-common">{{ fixedCommon || '—' }}</p>
        </div>
        <div v-if="fixedCosRole" class="cos-fixed-layer">
          <b>CoS 角色提示词</b>
          <p data-testid="cos-fixed-role">{{ fixedCosRole }}</p>
        </div>
        <div class="cos-fixed-layer">
          <b>硬规则</b>
          <p data-testid="cos-fixed-hardrules">{{ fixed?.hardRules || '—' }}</p>
        </div>
      </details>

      <div class="cos-skill-block">
        <div class="cos-skill-head">
          <span class="field-label">Skills</span>
          <button
            type="button"
            class="cos-skill-manage"
            data-testid="cos-skills-manage"
            @click="openSkillsRepo"
          >管理 skill 仓库</button>
        </div>
        <p v-if="skillsError" class="cos-inline-error" role="alert">
          Skills 仓库读取失败。{{ skills.error || '' }}
          <button type="button" class="settings-text-btn" @click="retrySkills">重试</button>
        </p>
        <Skeleton
          v-else-if="skills.loading && !skills.loaded"
          variant="text"
          :lines="2"
          test-id="cos-skills-loading"
        />
        <div v-else-if="skillOptions.length" class="skill-cfg-list cos-skill-list" data-testid="cos-skills">
          <label
            v-for="skill in skillOptions"
            :key="skill.id"
            class="skill-cfg-row"
            :class="{ disabled: !skill.enabled }"
            :data-skill-id="skill.id"
          >
            <input
              type="checkbox"
              :checked="draft.skills.includes(skill.id)"
              :disabled="!skill.enabled || busy"
              :data-testid="`cos-skill-${skill.id}`"
              @change="toggleSkill(skill.id)"
            />
            <span class="skill-picker-copy">
              <span class="skill-picker-name">{{ skill.name }}<span class="skill-picker-tag">{{ skill.id }}</span></span>
              <span v-if="skill.description" class="skill-picker-desc">{{ skill.description }}</span>
            </span>
          </label>
        </div>
        <EmptyState
          v-else-if="skills.loaded"
          title="仓库里还没有 skill"
          description="Skill 让 agent 复用一套做法；点右上角「管理 skill 仓库」创建后回来勾选。"
          data-testid="cos-skills-empty"
        />
        <p v-if="defaultSkillWarning" class="cos-inline-warn" role="status" data-testid="cos-default-skill-warning">
          仓库中未全部启用 5 个 CoS 默认 skill：{{ DEFAULT_COS_SKILLS_LABEL }}；缺失或禁用的项下一轮不再注入，可在 skill 仓库启用。
        </p>
      </div>

      <p v-if="!hasReadyRuntime" class="cos-inline-warn" role="alert" data-testid="cos-no-runtime">
        没有可用 runtime，无法保存配置。
        <button type="button" class="settings-text-btn" :disabled="meta.loading" @click="recheckRuntimes">重新检测</button>
      </p>

      <p v-if="saveError" class="cos-inline-error" role="alert" data-testid="cos-save-error">
        保存失败：{{ saveError }}
        <button type="button" class="settings-text-btn" :disabled="busy" @click="saveCoS">重试</button>
      </p>
      <p v-if="actionError" class="cos-inline-error" role="alert" data-testid="cos-action-error">
        {{ actionError }}
        <button type="button" class="settings-text-btn" :disabled="busy" @click="retryAction?.()">重试</button>
      </p>

      <div class="cos-actions">
        <Button
          variant="solid"
          size="sm"
          data-testid="cos-save"
          :disabled="busy || !hasReadyRuntime"
          :loading="cos.saving"
          :on-click="saveCoS"
        >保存配置</Button>
        <Button
          size="sm"
          :data-testid="running ? 'cos-stop' : 'cos-start'"
          :disabled="busy || !hasReadyRuntime"
          :loading="stopping || cos.starting"
          :on-click="toggleStatus"
        >{{ running ? '停止 CoS' : '启动 CoS' }}</Button>
        <Button
          v-if="running"
          size="sm"
          data-testid="cos-restart"
          :disabled="busy"
          :loading="cos.restarting"
          :on-click="restartCoS"
        >重启</Button>
        <Button
          size="sm"
          variant="quiet"
          data-testid="cos-reset"
          :disabled="busy"
          :loading="cos.resetting"
          :data-armed="resetArmed ? 'true' : 'false'"
          :on-click="onResetClick"
        >{{ resetArmed ? '再点一次确认重置' : '重置会话' }}</Button>
        <span v-if="feedback" class="config-toast-inline" role="status" data-testid="cos-feedback">{{ feedback }}</span>
        <span v-else-if="cosDirty" class="cos-dirty-hint" data-testid="cos-dirty">有未保存的修改</span>
      </div>

      <p v-if="resetArmed" class="cos-inline-warn" role="status" data-testid="cos-reset-warning">
        重置会清空对话上下文；长期知识文档保留。
      </p>
      <p v-else class="set-hint cos-save-hint">保存后下一条消息自动生效。</p>
    </div>

    <CoSCreateDialog v-if="createOpen" :on-close="closeCreate" :on-navigate="props.onNavigate" />
  </div>
</template>

<style scoped>
.cos-settings-wrap {
  display: block;
}
.cos-space-block {
  margin: var(--space-2-5) 0;
  padding: var(--space-2-5) var(--space-3);
  border: 1px solid var(--hair);
  border-radius: 6px;
  background: var(--sheet-2);
}
.cos-space-head {
  display: flex;
  align-items: baseline;
  gap: var(--space-2);
  flex-wrap: wrap;
  margin-bottom: var(--space-1-5);
}
.cos-space-hint {
  font-size: 10px;
  color: var(--muted);
}
.cos-space-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: var(--space-1-5) var(--space-3);
}
.cos-space-item {
  display: grid;
  gap: 2px;
  min-width: 0;
}
.cos-space-k {
  font-size: 10px;
  color: var(--muted);
}
.cos-space-v {
  font-size: 10.5px;
  color: var(--ink-2);
  overflow-wrap: anywhere;
}
.settings-empty {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  flex-wrap: wrap;
  padding: var(--space-2) 0;
}
.settings-empty-text {
  margin: 0;
  font-size: 12.5px;
  color: var(--ink-2);
}
.settings-error {
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--red);
}
.settings-text-btn {
  border: 0;
  background: none;
  padding: 0;
  margin-left: var(--space-1);
  font-size: inherit;
  color: var(--copper-ink);
  text-decoration: underline;
  cursor: pointer;
}
.settings-text-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.cos-form-grid {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}
.cos-form-grid--three {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}
.cos-inline-error {
  margin: 0 0 var(--space-2-5);
  font-size: 11px;
  line-height: 1.6;
  color: var(--red);
}
.cos-skill-note {
  margin: 0;
  font-size: 11px;
  line-height: 1.6;
  color: var(--muted);
}
.cos-skill-manage {
  margin-left: auto;
  border: 0;
  background: none;
  padding: 0;
  font-size: 10.5px;
  line-height: 1.5;
  color: var(--copper-ink);
  cursor: pointer;
}
.cos-skill-manage:hover {
  text-decoration: underline;
}
.cos-status-tag {
  gap: var(--space-1);
}
.cos-status-tag .dot {
  width: 5px;
  height: 5px;
  background: currentColor;
}
.cos-status-tag.tone-ok {
  color: var(--green);
  border-color: var(--green);
}
.cos-status-tag.tone-idle {
  color: var(--copper-ink);
  border-color: var(--hair-strong);
}
.cos-status-tag.tone-bad {
  color: var(--red);
  border-color: var(--red);
}
.cos-status-tag.tone-muted {
  color: var(--muted);
}
.cos-dirty-hint {
  font-size: 10px;
  color: var(--muted);
}
.cos-prompt-head { display: flex; align-items: center; justify-content: space-between; gap: var(--space-2); flex-wrap: wrap; margin-bottom: var(--space-1); }
.cos-fixed-layers { border: 1px solid var(--hair); border-radius: 6px; background: var(--sheet-2); padding: var(--space-2-5) var(--space-3); font-size: 11px; line-height: 1.6; color: var(--ink-2); }
.cos-fixed-layers > summary { cursor: pointer; font-weight: 500; color: var(--ink); }
.cos-fixed-layer { margin-top: var(--space-2); }
.cos-fixed-layer b { display: block; font-size: 11.5px; }
.cos-fixed-layer p { margin: var(--space-0-5) 0 0; white-space: pre-wrap; overflow-wrap: anywhere; }
@media (max-width: 720px) {
  .cos-form-grid,
  .cos-form-grid--three {
    grid-template-columns: 1fr;
  }
  .cos-actions {
    row-gap: var(--space-2);
  }
  .config-toast-inline {
    margin-left: 0;
    flex-basis: 100%;
  }
}
</style>
