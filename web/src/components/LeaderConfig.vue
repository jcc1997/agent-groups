<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import type {
  Agent,
  EffectiveAgentConfig,
  EffectiveAgentPermissions,
  PersonaTemplate,
  PromptPreview,
} from '../api/types'
import type { ExecutionNode } from '../api/nodes'
import {
  getAgentDetail,
  patchAgentConfig,
  patchAgentConfigResult,
  resetAgentSession,
  restartAgent,
  retryAgent,
  stopAgent,
  type AgentDetail,
} from '../api/agents'
import { errorMessage } from '../api/client'
import { listNodes, refreshNodeModels } from '../api/nodes'
import { getPromptPreview } from '../api/personaTemplates'
import { agentStatusLabel, displayStatus } from '../lib/agent'
import { agentErrorDisplay, computeAgentOffline, isAgentError } from '../lib/cosStatus'
import { isTeamRoomKind } from '../lib/roomIdentity'
import { useUnsavedChanges } from '../composables/useUnsavedChanges'
import { isNotFoundError } from '../lib/projectView'
import { usePageSettled } from '../lib/pageSettled'
import { scrollElementIntoView } from '../lib/hashScroll'
import { nodeMetaFor, type NiumaFormValue } from '../lib/leaderView'
import {
  modelErrorForRuntime,
  modelHintForRuntime,
  modelOptionsForRuntime,
  modelSourceForRuntime,
  nodeRuntimeOptions,
  type NodeRuntimeOption,
} from '../lib/nodeRuntimes'
import { fixedLayerText, previewLayer, promptSourceLabel } from '../lib/personaTemplates'
import { useAgentsStore } from '../stores/agents'
import { useEventsStore } from '../stores/events'
import { useMetaStore } from '../stores/meta'
import { usePersonaTemplatesStore } from '../stores/personaTemplates'
import { useProjectsStore } from '../stores/projects'
import { useSitesStore } from '../stores/sites'
import { useSkillsStore } from '../stores/skills'
import { useTeamStore } from '../stores/team'
import { useUiStore } from '../stores/ui'
import PersonaTemplatePicker from './persona/PersonaTemplatePicker.vue'
import Avatar from './ui/Avatar.vue'
import Button from './ui/Button.vue'
import EmptyState from './ui/EmptyState.vue'
import ErrorBanner from './ui/ErrorBanner.vue'
import Field from './ui/Field.vue'
import Icon from './ui/Icon.vue'
import IconButton from './ui/IconButton.vue'
import ModelPicker from './ui/ModelPicker.vue'
import ListRow from './ui/ListRow.vue'
import RuntimeBadge from './ui/RuntimeBadge.vue'
import SectionHeader from './ui/SectionHeader.vue'
import SelectInput from './ui/SelectInput.vue'
import SkillChecklist from './ui/SkillChecklist.vue'
import SplitLayout from './ui/SplitLayout.vue'
import StatusDot from './ui/StatusDot.vue'
import Switch from './ui/Switch.vue'
import Tag from './ui/Tag.vue'
import Textarea from './ui/Textarea.vue'
import TextInput from './ui/TextInput.vue'
import NiumaDialog from './skills/NiumaDialog.vue'

/**
 * Leader 配置（01 基础 / 02 提示词 / 03 Skills / 04 工具与权限 / 05 团队）。
 *
 * Real data: GET /agents/{id} → {agent, config, effectiveConfig, inherited};
 * save uses PATCH /agents/{id}/config (merge-patch, canonical permission keys).
 * Skills are ids from the shared repo; the Team section is real niuma management
 * via POST /agents + PATCH /agents/{id}/config + start/stop.
 */
const props = defineProps<{ leaderId: string; onBack: () => void }>()

const agents = useAgentsStore()
const events = useEventsStore()
const meta = useMetaStore()
const projects = useProjectsStore()
const personaTemplates = usePersonaTemplatesStore()
const skillsStore = useSkillsStore()
const sites = useSitesStore()
const team = useTeamStore()
const ui = useUiStore()
const router = useRouter()

const sections = [
  { id: 'now', anchor: 'cfg-now', hash: 'now', num: '00', label: '运行状态', title: '运行状态' },
  { id: 'basic', anchor: 'cfg-basic', hash: 'model', num: '01', label: '基础', title: '基础' },
  { id: 'prompt', anchor: 'cfg-prompt', hash: 'prompt', num: '02', label: '提示词', title: '提示词' },
  { id: 'skills', anchor: 'cfg-skills', hash: 'skills', num: '03', label: 'Skills', title: 'Skills' },
  { id: 'tools', anchor: 'cfg-tools', hash: 'tools', num: '04', label: '工具与权限', title: '工具与权限' },
  { id: 'team', anchor: 'cfg-team', hash: 'team', num: '05', label: '团队', title: '团队' },
] as const

const active = ref<string>('now')
const root = ref<HTMLElement | null>(null)
let scroller: HTMLElement | null = null

const loading = ref(false)
const error = ref('')
const detailLoaded = ref(false)
const loadNotFound = ref(false)
const savedHint = ref('')
const saving = ref(false)
const savingSkills = ref(false)
const restarting = ref(false)
/** Retry action for a failed "restart when idle" request (config already saved). */
const scheduleRetry = ref<(() => Promise<void>) | null>(null)
const skillsHint = ref('')
const detail = ref<AgentDetail | null>(null)
const nodes = ref<ExecutionNode[]>([])

const agent = computed<Agent | undefined>(() => detail.value?.agent ?? agents.byId.get(props.leaderId))
const isArchived = computed(() => (agent.value?.statusRaw ?? '').toLowerCase() === 'archived')
const restartPending = computed(() => agent.value?.restartPending === true)

/* ------------------------------- fields --------------------------------- */

const nameValue = ref('')
const runtimeId = ref('')
const modelValue = ref('')
const providerValue = ref('')
const languageValue = ref('')
const prompt = ref('')
const personaTemplateId = ref('')
const initialPersonaTemplateId = ref('')
const initialRuntimeId = ref('')
const initialModelValue = ref('')
const initialProviderValue = ref('')
const initialNodeId = ref('')
const promptPreview = ref<PromptPreview | null>(null)
const promptPreviewError = ref('')
const skills = ref<string[]>([])
// No UI entry (feedback 209): kept only to round-trip the stored flag on save.
const inheritLeaderConfig = ref(true)
const permissions = ref<
  Required<Pick<EffectiveAgentPermissions, 'allowCreateNiuma' | 'workspaceAccess' | 'networkAccess'>> & {
    maxNiuma: number
  }
>({
  allowCreateNiuma: true,
  workspaceAccess: true,
  networkAccess: true,
  maxNiuma: 5,
})

const effective = ref<EffectiveAgentConfig>({})
const inherited = ref<Record<string, boolean>>({})

const leaderNode = computed(() => nodes.value.find((node) => node.id === agent.value?.nodeId))
const runtimeOptions = computed<NodeRuntimeOption[]>(() =>
  nodeRuntimeOptions(leaderNode.value, meta.runtimes),
)
const activeRuntime = computed<NodeRuntimeOption | undefined>(
  () => runtimeOptions.value.find((item) => item.id === runtimeId.value) ?? runtimeOptions.value[0],
)
const modelOptions = computed(() => modelOptionsForRuntime(activeRuntime.value))
const modelSource = computed(() => modelSourceForRuntime(activeRuntime.value))
const modelHint = computed(() => modelHintForRuntime(activeRuntime.value))
const modelRefreshError = ref('')
const modelsRetrying = ref(false)
const modelError = computed(() => modelErrorForRuntime(activeRuntime.value, modelRefreshError.value))
const projectOptions = computed(() => projects.projects)
const repoSkills = computed(() => skillsStore.selectable())
const skillsAvailable = computed(() => skillsStore.available !== false)
const skillsLoaded = computed(() => skillsStore.loaded)
const selectedEnabledSkills = computed(() =>
  skills.value.filter((id) => skillsStore.byId.get(id)?.enabled === true),
)

const workspaceBinding = computed(() => detail.value?.workspaceBinding ?? agent.value?.workspaceBinding)
const workspace = computed(() => detail.value?.workspace ?? workspaceBinding.value?.path ?? agent.value?.workspace ?? '')
const workspaceProject = computed(() => workspaceBinding.value?.projectId ?? agent.value?.workspaceBinding?.projectId ?? '')
const branch = computed(() => detail.value?.branch ?? workspaceBinding.value?.branch ?? agent.value?.branch ?? '')
const nodeMeta = computed(() => nodeMetaFor(nodes.value, agent.value?.nodeId))
const nowTask = computed(() => {
  const current = agent.value
  if (!current) return '—'
  if (current.currentTask && current.currentTaskId) return `${current.currentTask}（${current.currentTaskId}）`
  return current.currentTask || current.currentTaskId || '—'
})
function dotForStatus(status: string): 'busy' | 'idle' | 'off' | 'stalled' {
  if (status === 'busy' || status === 'starting') return 'busy'
  if (status === 'idle') return 'idle'
  if (status === 'stalled' || status === 'unreplied') return 'stalled'
  return 'off'
}
const nowStatusDot = computed(() => {
  const current = agent.value
  if (!current || isArchived.value) return 'off' as const
  return dotForStatus(displayStatus(current))
})
const nowStatusLabel = computed(() => {
  const current = agent.value
  if (!current) return '—'
  return isArchived.value ? '已归档' : agentStatusLabel({ ...current, status: displayStatus(current) })
})
const nowLastError = computed(() => {
  const current = agent.value
  if (!current) return ''
  if (isAgentError(current) || current.lastError?.trim() || current.lastErrorKind) {
    return agentErrorDisplay(current)
  }
  const offline = computeAgentOffline(current, nodes.value)
  return offline.offline ? offline.reason : ''
})
const nowLastErrorAt = computed(() => agent.value?.lastErrorAt?.trim() || '')

function runtimeIdOf(displayName: string | undefined): string {
  if (!displayName || displayName === '—') return ''
  const lower = displayName.toLowerCase()
  const match = meta.runtimes.find(
    (item) => item.name === displayName || item.id === lower || item.id === displayName,
  )
  return match?.id ?? displayName
}

function isInherited(field: string): boolean {
  return inherited.value[field] === true
}

let applyingServerDetail = false

function applyDetail(data: AgentDetail): void {
  applyingServerDetail = true
  detail.value = data
  const a = data.agent
  const eff = data.effectiveConfig ?? a.effectiveConfig ?? {}
  effective.value = eff
  inherited.value = data.inherited ?? a.inherited ?? {}
  const raw = data.config ?? {}

  nameValue.value = a.name
  runtimeId.value = runtimeIdOf(eff.runtime && eff.runtime !== '—' ? eff.runtime : a.runtime)
  modelValue.value = eff.model ?? a.model ?? ''
  providerValue.value = typeof raw.provider === 'string' ? raw.provider : ''
  languageValue.value =
    eff.language ?? (typeof raw.language === 'string' ? raw.language : a.language ?? '')
  // Edit the stored config prompt (NOT the resolved effective fallback): an
  // empty stored prompt means "use template/default fallback" and must stay empty.
  prompt.value = typeof raw.prompt === 'string' ? raw.prompt : ''
  const provenance =
    typeof raw.personaTemplateId === 'string'
      ? raw.personaTemplateId
      : (eff.personaTemplateId ?? a.personaTemplateId ?? '')
  personaTemplateId.value = provenance
  initialPersonaTemplateId.value = provenance
  inheritLeaderConfig.value = eff.inheritLeaderConfig ?? true
  initialRuntimeId.value = runtimeId.value
  initialModelValue.value = modelValue.value
  initialProviderValue.value = providerValue.value
  initialNodeId.value = a.nodeId ?? ''

  const rawSkills = Array.isArray(raw.skills) ? (raw.skills as unknown[]).map(String) : []
  const effSkills = Array.isArray(eff.skills) ? eff.skills : rawSkills
  skills.value = [...new Set(effSkills.filter(Boolean))]

  const perms = eff.permissions ?? {}
  permissions.value = {
    allowCreateNiuma: perms.allowCreateNiuma ?? true,
    workspaceAccess: perms.workspaceAccess ?? perms.allowWorkspaceOps ?? true,
    networkAccess: perms.networkAccess ?? perms.allowNetwork ?? true,
    maxNiuma: typeof perms.maxNiuma === 'number' ? perms.maxNiuma : 5,
  }
  initialSnapshot.value = snapshot()
  queueMicrotask(() => {
    applyingServerDetail = false
  })
}

/* --------------------------------- dirty -------------------------------- */

function snapshot(): string {
  return JSON.stringify({
    name: nameValue.value,
    runtime: runtimeId.value,
    model: modelValue.value,
    provider: providerValue.value,
    language: languageValue.value,
    prompt: prompt.value,
    personaTemplateId: personaTemplateId.value,
    skills: skills.value,
    inheritLeaderConfig: inheritLeaderConfig.value,
    permissions: permissions.value,
  })
}
const initialSnapshot = ref('')
const dirty = computed(() => initialSnapshot.value !== '' && snapshot() !== initialSnapshot.value)
const { confirmLeave } = useUnsavedChanges(dirty)

watch(runtimeId, (next, previous) => {
  if (applyingServerDetail || !previous || next === previous) return
  modelValue.value = ''
  providerValue.value = ''
  modelRefreshError.value = ''
})

async function retryModels(): Promise<void> {
  if (modelsRetrying.value) return
  modelsRetrying.value = true
  modelRefreshError.value = ''
  try {
    const node = leaderNode.value
    if (node?.modelsRefresh) {
      try {
        await refreshNodeModels(node.id, runtimeId.value || undefined)
      } catch (cause) {
        modelRefreshError.value = `模型列表刷新失败：${errorMessage(cause)}`
      }
    }
    await loadNodesOnce()
  } finally {
    modelsRetrying.value = false
  }
}

/* -------------------------------- loading ------------------------------- */

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  loadNotFound.value = false
  try {
    await Promise.allSettled([
      meta.load(),
      projects.loadProjects(),
      skillsStore.load(true),
      personaTemplates.load(),
      sites.load(),
      agents.load(),
    ])
    const data = await getAgentDetail(props.leaderId)
    agents.upsert(data.agent)
    applyDetail(data)
    await loadPromptPreview()
  } catch (cause) {
    error.value = errorMessage(cause)
    loadNotFound.value = isNotFoundError(cause)
  } finally {
    loading.value = false
    detailLoaded.value = true
  }
  if (!loadNotFound.value && !initialHashApplied) void applyInitialHash()
}

usePageSettled(() =>
  !detailLoaded.value ? 'pending' : loadNotFound.value ? 'not_found' : 'ok',
)

/** Effective prompt layers for the read-only L0 preview + persona source (M9). */
async function loadPromptPreview(): Promise<void> {
  promptPreviewError.value = ''
  try {
    promptPreview.value = await getPromptPreview(props.leaderId)
  } catch (cause) {
    promptPreview.value = null
    promptPreviewError.value = errorMessage(cause)
  }
}

const fixedCommon = computed(() =>
  fixedLayerText('commonPrompt', meta.meta?.promptDefaults, promptPreview.value),
)
const fixedRole = computed(() => {
  const text = fixedLayerText(
    'rolePrompt',
    meta.meta?.promptDefaults,
    promptPreview.value,
    agent.value?.role || 'leader',
  )
  // Legacy fixtures only carry the old common aliases; don't repeat them twice.
  return text && text !== fixedCommon.value ? text : ''
})
const fixedHardRules = computed(() =>
  fixedLayerText('hardRules', meta.meta?.promptDefaults, promptPreview.value),
)
const promptVersion = computed(
  () => meta.meta?.promptDefaults?.promptVersion || promptPreview.value?.promptVersion || '',
)
const effectivePersonaSource = computed(() =>
  promptSourceLabel(promptPreview.value?.personaSource, promptPreview.value?.personaTemplateId),
)
const personaFallbackText = computed(
  () => previewLayer(promptPreview.value, 'persona')?.text ?? '',
)

function applyPersonaTemplate(template: PersonaTemplate): void {
  prompt.value = template.body
}

async function loadNodesOnce(): Promise<void> {
  try {
    nodes.value = await listNodes()
  } catch {
    // node label degrades to nodeId
  }
}

/* -------------------------------- saving -------------------------------- */

function patchNeedsRestart(patch: Record<string, unknown>): boolean {
  const runtimeChanged =
    typeof patch.runtime === 'string' && patch.runtime !== initialRuntimeId.value
  const modelChanged =
    typeof patch.model === 'string' && patch.model !== initialModelValue.value
  const providerChanged =
    typeof patch.provider === 'string' && patch.provider !== initialProviderValue.value
  const nodeChanged =
    typeof patch.nodeId === 'string' && patch.nodeId !== initialNodeId.value
  const nameChanged =
    typeof patch.name === 'string' && patch.name !== agent.value?.name
  return runtimeChanged || modelChanged || providerChanged || nodeChanged || nameChanged
}

async function save(): Promise<void> {
  if (saving.value) return
  saving.value = true
  error.value = ''
  savedHint.value = ''
  scheduleRetry.value = null
  let needsRestart = false
  let saved = false
  try {
    const patch: Record<string, unknown> = {
      prompt: prompt.value,
      permissions: {
        allowCreateNiuma: permissions.value.allowCreateNiuma,
        maxNiuma: Math.max(1, Math.min(20, Number(permissions.value.maxNiuma) || 5)),
        workspaceAccess: permissions.value.workspaceAccess,
        networkAccess: permissions.value.networkAccess,
      },
      inheritLeaderConfig: inheritLeaderConfig.value,
    }
    if (nameValue.value.trim() && nameValue.value.trim() !== agent.value?.name) {
      patch.name = nameValue.value.trim()
    }
    if (skillsAvailable.value && skillsLoaded.value) patch.skills = selectedEnabledSkills.value
    if (runtimeId.value) patch.runtime = runtimeId.value
    patch.model = modelValue.value.trim()
    if (providerValue.value.trim() !== (typeof detail.value?.config.provider === 'string' ? detail.value?.config.provider : '')) {
      patch.provider = providerValue.value.trim()
    }
    if (languageValue.value) patch.language = languageValue.value
    // Provenance only (never a live link): send it when the selected template changed.
    if (personaTemplateId.value !== initialPersonaTemplateId.value) {
      patch.personaTemplateId = personaTemplateId.value
    }
    needsRestart = patchNeedsRestart(patch)

    const result = await patchAgentConfigResult(props.leaderId, patch)
    if (result.agent) agents.upsert(result.agent)
    saved = true
    if (result.hotReloaded) savedHint.value = '配置已保存；已热更生效。'
    else if (needsRestart) savedHint.value = '配置已保存；重启该 Leader 后生效（现在重启或等它空下来后重启）。'
    else savedHint.value = '配置已保存；下一条消息自动生效。'
    ui.toast('leader 配置已保存')
    initialSnapshot.value = ''
    await load()
  } catch (cause) {
    error.value = errorMessage(cause)
    ui.toast(`保存失败：${error.value}`, 'error')
  } finally {
    saving.value = false
  }
  if (saved && needsRestart) await askRestartAfterSave()
}

/** Skills section saves PATCH `skills` only (contract §7). */
async function saveSkillsOnly(): Promise<void> {
  if (!skillsAvailable.value || !skillsLoaded.value || savingSkills.value) return
  savingSkills.value = true
  skillsHint.value = ''
  try {
    const result = await patchAgentConfigResult(props.leaderId, {
      skills: selectedEnabledSkills.value,
    })
    if (result.agent) agents.upsert(result.agent)
    skillsHint.value = result.warning
      ? `Skills 已保存；下一条消息自动生效。（${result.warning}）`
      : 'Skills 已保存；下一条消息自动生效。'
    ui.toast('leader skills 已保存')
    await load()
  } catch (cause) {
    skillsHint.value = `保存失败：${errorMessage(cause)}`
    ui.toast('保存 skills 失败', 'error')
  } finally {
    savingSkills.value = false
  }
}

/* -------------------------------- restart -------------------------------- */

const RESTART_CONFIRM_BODY =
  '重启会中断正在进行的回复并重启 Leader 进程；会话、工作区与知识库会保留。'
const RESTART_CONFIRM_DIRTY =
  '当前有未保存的修改：这些修改不会被保存或应用，重启后将被丢弃。'

async function performRestart(): Promise<void> {
  if (restarting.value) return
  restarting.value = true
  error.value = ''
  savedHint.value = ''
  scheduleRetry.value = null
  try {
    const updated = await restartAgent(props.leaderId)
    if (updated) agents.upsert(updated)
    await load()
    if (error.value) {
      // Restart itself succeeded; only the follow-up detail refresh failed.
      ui.toast(`Leader 已重启，但配置刷新失败：${error.value}`, 'error')
      return
    }
    savedHint.value = 'Leader 已重启；会话与工作区保留。'
    ui.toast(savedHint.value)
  } catch (cause) {
    error.value = `重启失败：${errorMessage(cause)}`
    ui.toast(error.value, 'error')
  } finally {
    restarting.value = false
  }
}

type RestartChoice = 'now' | 'wait' | 'dismiss'

/** Shared save→restart prompt for Leader and Niuma config (PRD-03). */
async function askRestartChoice(
  subject: string,
  testIds: { confirmTestId: string; cancelTestId: string },
): Promise<RestartChoice> {
  let dismissed = false
  const result = await ui.confirm({
    title: '保存成功，需要重启才生效',
    body: `Runtime、模型、节点或名称修改需要重启 ${subject}，现在重启，还是等它空下来？`,
    confirmLabel: '现在重启',
    cancelLabel: '等它空下来',
    confirmTestId: testIds.confirmTestId,
    cancelTestId: testIds.cancelTestId,
    onDismiss: () => {
      dismissed = true
    },
  })
  if (result.ok) return 'now'
  // Closing the dialog (× / backdrop / Escape) does nothing; only the explicit
  // "等它空下来" cancel button schedules the deferred restart.
  return dismissed ? 'dismiss' : 'wait'
}

async function scheduleLeaderRestart(): Promise<void> {
  if (restarting.value || isArchived.value) return
  restarting.value = true
  error.value = ''
  savedHint.value = ''
  scheduleRetry.value = null
  try {
    const updated = await restartAgent(props.leaderId, { when: 'idle' })
    if (updated) agents.upsert(updated)
    await load()
    if (error.value) {
      ui.toast(`已安排重启，但配置刷新失败：${error.value}`, 'error')
      return
    }
    // Queued while active → restartPending=true; otherwise the hub already
    // ran the stop→start immediately (idle/stopped/error/created).
    if (updated?.restartPending === true || agent.value?.restartPending === true) {
      savedHint.value = '已安排：等 Leader 空下来后自动重启生效。'
    } else {
      savedHint.value = 'Leader 已重启；会话与工作区保留。'
    }
    ui.toast(savedHint.value)
  } catch (cause) {
    error.value = `配置已保存，但安排重启失败：${errorMessage(cause)}`
    scheduleRetry.value = () => scheduleLeaderRestart()
    ui.toast(error.value, 'error')
  } finally {
    restarting.value = false
  }
}

async function retryScheduledRestart(): Promise<void> {
  const retry = scheduleRetry.value
  if (!retry) return
  await retry()
}

async function askRestartAfterSave(): Promise<void> {
  if (restarting.value || isArchived.value) return
  const choice = await askRestartChoice('Leader', {
    confirmTestId: 'config-save-restart-confirm',
    cancelTestId: 'config-save-restart-cancel',
  })
  if (choice === 'now') await performRestart()
  else if (choice === 'wait') await scheduleLeaderRestart()
}

async function restartLeader(): Promise<void> {
  if (restarting.value || isArchived.value) return
  const result = await ui.confirm({
    title: '重启 Leader？',
    body: dirty.value
      ? `${RESTART_CONFIRM_BODY} ${RESTART_CONFIRM_DIRTY}`
      : RESTART_CONFIRM_BODY,
    confirmLabel: '重启',
    cancelLabel: '取消',
    danger: true,
    confirmTestId: 'config-restart-confirm',
    cancelTestId: 'config-restart-cancel',
  })
  if (!result.ok || restarting.value) return
  await performRestart()
}

/* -------------------------------- now actions --------------------------- */

const stopping = ref(false)
const resettingSession = ref(false)
const retryingNow = ref(false)
const nowModelOpen = ref(false)
const nowModelValue = ref('')
const nowChangingModel = ref(false)

async function stopLeader(): Promise<void> {
  if (stopping.value || restarting.value || isArchived.value) return
  const result = await ui.confirm({
    title: '停止 Leader？',
    body: '停止会中断正在进行的回复；会话、工作区与知识库会保留。',
    confirmLabel: '停止',
    cancelLabel: '取消',
    danger: true,
    confirmTestId: 'config-now-stop-confirm',
    cancelTestId: 'config-now-stop-cancel',
  })
  if (!result.ok || stopping.value) return
  stopping.value = true
  error.value = ''
  savedHint.value = ''
  scheduleRetry.value = null
  try {
    const updated = await stopAgent(props.leaderId)
    if (updated) agents.upsert(updated)
    await load()
    if (error.value) {
      ui.toast(`Leader 已停止，但配置刷新失败：${error.value}`, 'error')
      return
    }
    savedHint.value = 'Leader 已停止；会话与工作区保留。'
    ui.toast(savedHint.value)
  } catch (cause) {
    error.value = `停止失败：${errorMessage(cause)}`
    ui.toast(error.value, 'error')
  } finally {
    stopping.value = false
  }
}

async function retryNow(): Promise<void> {
  if (retryingNow.value || isArchived.value) return
  retryingNow.value = true
  error.value = ''
  savedHint.value = ''
  scheduleRetry.value = null
  try {
    const updated = await retryAgent(props.leaderId)
    if (updated) agents.upsert(updated)
    await load()
    if (error.value) return
    savedHint.value = '已重试；配置已刷新。'
    ui.toast(savedHint.value)
  } catch (cause) {
    error.value = `重试失败：${errorMessage(cause)}`
    ui.toast(error.value, 'error')
  } finally {
    retryingNow.value = false
  }
}

function toggleNowModel(): void {
  if (nowModelOpen.value) {
    nowModelOpen.value = false
    return
  }
  nowModelValue.value = agent.value?.model ?? modelValue.value
  error.value = ''
  nowModelOpen.value = true
}

async function changeNowModel(value: string): Promise<void> {
  if (!value || nowChangingModel.value || isArchived.value) return
  nowChangingModel.value = true
  error.value = ''
  savedHint.value = ''
  scheduleRetry.value = null
  try {
    const patched = await patchAgentConfig(props.leaderId, { model: value })
    if (patched) agents.upsert(patched)
    const updated = await restartAgent(props.leaderId)
    if (updated) agents.upsert(updated)
    await load()
    if (error.value) return
    nowModelOpen.value = false
    savedHint.value = '已换模型并重启；新模型已生效。'
    ui.toast(savedHint.value)
  } catch (cause) {
    error.value = `换模型失败：${errorMessage(cause)}`
    ui.toast(error.value, 'error')
  } finally {
    nowChangingModel.value = false
  }
}

async function resetLeaderSession(): Promise<void> {
  if (resettingSession.value || restarting.value || isArchived.value) return
  const result = await ui.confirm({
    title: '清空 Leader 会话？',
    body: '将清空当前会话记录；知识库与工作区保留，不会删除文件。',
    confirmLabel: '清空会话',
    cancelLabel: '取消',
    danger: true,
    confirmTestId: 'config-now-reset-confirm',
    cancelTestId: 'config-now-reset-cancel',
  })
  if (!result.ok || resettingSession.value) return
  resettingSession.value = true
  error.value = ''
  savedHint.value = ''
  scheduleRetry.value = null
  try {
    const updated = await resetAgentSession(props.leaderId)
    if (updated) agents.upsert(updated)
    await load()
    if (error.value) {
      ui.toast(`Leader 会话已清空，但配置刷新失败：${error.value}`, 'error')
      return
    }
    savedHint.value = 'Leader 会话已清空；知识库和工作区保留。'
    ui.toast(savedHint.value)
  } catch (cause) {
    error.value = `清空会话失败：${errorMessage(cause)}`
    ui.toast(error.value, 'error')
  } finally {
    resettingSession.value = false
  }
}

/* ------------------------------- navigation ----------------------------- */

async function handleBack(): Promise<void> {
  if (!(await confirmLeave())) return
  props.onBack()
}

async function manageSkillsRepo(): Promise<void> {
  if (!(await confirmLeave({ confirmLabel: '去管理' }))) return
  void router.push('/settings/skills')
}

/* -------------------------------- scrolling ----------------------------- */

function scrollTo(id: string, anchor: string): void {
  active.value = id
  const target = document.getElementById(anchor)
  if (target) scrollElementIntoView(target, { behavior: 'smooth', block: 'start' })
}

function onScroll(): void {
  if (!scroller) return
  const top = scroller.getBoundingClientRect().top + 88
  let current: string = sections[0].id
  for (const section of sections) {
    const el = document.getElementById(section.anchor)
    if (el && el.getBoundingClientRect().top <= top) current = section.id
  }
  active.value = current
}

function currentHashKey(): string {
  const routeHash = router.currentRoute.value?.hash ?? ''
  const raw = routeHash || window.location.hash || ''
  return raw.replace(/^#/, '')
}

function resolveHashTarget(key: string): { sectionId: string; target: string } | undefined {
  if (!key) return undefined
  if (key === 'model') return { sectionId: 'basic', target: 'model' }
  const section = sections.find(
    (item) => item.hash === key || item.anchor === key || item.id === key,
  )
  if (!section) return undefined
  return { sectionId: section.id, target: section.anchor }
}

function scrollToHash(key = currentHashKey()): void {
  const resolved = resolveHashTarget(key)
  if (!resolved) return
  active.value = resolved.sectionId
  const target = document.getElementById(resolved.target)
  if (target) scrollElementIntoView(target, { behavior: 'smooth', block: 'start' })
}

let initialHashApplied = false

async function applyInitialHash(): Promise<void> {
  if (initialHashApplied) return
  initialHashApplied = true
  await nextTick()
  scrollToHash()
}

watch(
  () => router.currentRoute.value?.hash ?? '',
  (hash) => {
    if (!hash) return
    void nextTick().then(() => scrollToHash(hash.replace(/^#/, '')))
  },
)

/* -------------------------------- team ---------------------------------- */

const niumaDialogOpen = ref(false)
const editingWorker = ref<Agent | null>(null)
const niumaSubmitting = ref(false)
const niumaError = ref('')

const workers = computed(() => team.workersFor(props.leaderId))
const teamLoading = computed(() => Boolean(team.loadingByLeader[props.leaderId]))
const teamError = computed(() => team.errorByLeader[props.leaderId] ?? '')

async function loadTeam(force = false): Promise<void> {
  await team.load(props.leaderId, force)
  await team.loadDetails(props.leaderId, force)
}

function workerNode(worker: Agent) {
  return nodeMetaFor(nodes.value, worker.nodeId)
}

function workerSite(worker: Agent): string {
  // `sites.store.siteLabelOf` resolves the label owner by agentId; for a niuma
  // row the owner should be its leader (same room, "<leader> office room").
  const site = sites.byAgentId.get(worker.id)
  if (!site) return ''
  if (isTeamRoomKind(site.room)) {
    return `${agent.value?.name || props.leaderId} office room`
  }
  return sites.siteLabelOf(worker.id)
}

function workerStatusLabel(worker: Agent): string {
  return agentStatusLabel({ ...worker, status: displayStatus(worker) })
}
function workerDot(worker: Agent): 'busy' | 'idle' | 'off' | 'stalled' {
  return dotForStatus(displayStatus(worker))
}

function workerSkillNames(worker: Agent): string[] {
  return (worker.effectiveConfig?.skills ?? []).map((id) => skillsStore.labelFor(id))
}

function canStart(worker: Agent): boolean {
  return worker.status === 'stopped' || worker.status === 'error'
}
function canStop(worker: Agent): boolean {
  return worker.status === 'idle' || worker.status === 'busy' || worker.status === 'starting' || worker.status === 'stalled'
}

const restartingWorkerId = ref('')
async function startWorker(worker: Agent): Promise<void> {
  const updated = await team.start(worker.id)
  if (!updated && team.actionError) ui.toast(`启动失败：${team.actionError}`, 'error')
}
async function stopWorker(worker: Agent): Promise<void> {
  const updated = await team.stop(worker.id)
  if (!updated && team.actionError) ui.toast(`停止失败：${team.actionError}`, 'error')
}
async function restartWorker(worker: Agent): Promise<void> {
  if (restartingWorkerId.value || isArchived.value) return
  const result = await ui.confirm({
    title: `重启 niuma「${worker.name}」？`,
    body: '重启会中断正在进行的回复并重启该 niuma 进程；会话、工作区与知识库会保留。',
    confirmLabel: '重启',
    cancelLabel: '取消',
    danger: true,
    confirmTestId: 'niuma-restart-confirm',
    cancelTestId: 'niuma-restart-cancel',
  })
  if (!result.ok || restartingWorkerId.value) return
  await performWorkerRestart(worker)
}

async function performWorkerRestart(worker: Agent): Promise<void> {
  if (restartingWorkerId.value) return
  restartingWorkerId.value = worker.id
  team.actionError = ''
  error.value = ''
  savedHint.value = ''
  scheduleRetry.value = null
  try {
    const updated = await restartAgent(worker.id)
    if (updated) agents.upsert(updated)
    await loadTeam(true)
    savedHint.value = `niuma「${worker.name}」已重启；会话与工作区保留。`
    ui.toast(savedHint.value)
  } catch (cause) {
    const message = `重启失败：${errorMessage(cause)}`
    team.actionError = message
    error.value = message
    ui.toast(message, 'error')
  } finally {
    restartingWorkerId.value = ''
  }
}

async function scheduleWorkerRestart(worker: Agent): Promise<void> {
  if (restartingWorkerId.value || isArchived.value) return
  restartingWorkerId.value = worker.id
  team.actionError = ''
  error.value = ''
  savedHint.value = ''
  scheduleRetry.value = null
  try {
    const updated = await restartAgent(worker.id, { when: 'idle' })
    if (updated) agents.upsert(updated)
    await loadTeam(true)
    const pending =
      updated?.restartPending === true ||
      workers.value.find((item) => item.id === worker.id)?.restartPending === true
    if (pending) {
      savedHint.value = `已安排：等 niuma「${worker.name}」空下来后自动重启生效。`
    } else {
      savedHint.value = `niuma「${worker.name}」已重启；会话与工作区保留。`
    }
    ui.toast(savedHint.value)
  } catch (cause) {
    const message = `配置已保存，但安排重启失败：${errorMessage(cause)}`
    team.actionError = message
    error.value = message
    scheduleRetry.value = () => scheduleWorkerRestart(worker)
    ui.toast(message, 'error')
  } finally {
    restartingWorkerId.value = ''
  }
}

async function askNiumaRestartAfterSave(worker: Agent): Promise<void> {
  if (restartingWorkerId.value || isArchived.value) return
  const choice = await askRestartChoice(`niuma「${worker.name}」`, {
    confirmTestId: 'niuma-config-save-restart-confirm',
    cancelTestId: 'niuma-config-save-restart-cancel',
  })
  if (choice === 'now') await performWorkerRestart(worker)
  else if (choice === 'wait') await scheduleWorkerRestart(worker)
}

async function openEditNiuma(worker: Agent): Promise<void> {
  niumaError.value = ''
  try {
    await team.loadDetails(props.leaderId, true)
  } catch {
    // best effort
  }
  editingWorker.value = team.workersFor(props.leaderId).find((item) => item.id === worker.id) ?? worker
  niumaDialogOpen.value = true
}

function closeNiumaDialog(): void {
  niumaDialogOpen.value = false
  editingWorker.value = null
  niumaError.value = ''
}

async function submitNiuma(value: NiumaFormValue): Promise<void> {
  if (niumaSubmitting.value) return
  niumaSubmitting.value = true
  niumaError.value = ''
  let restartAfterSave: Agent | null = null
  try {
    const worker = editingWorker.value
    if (!worker) throw new Error('未找到要配置的 niuma。')
    const patch: Record<string, unknown> = {
      prompt: value.prompt,
      inheritLeaderConfig: value.inheritLeaderConfig,
      skills: value.skills,
    }
    const currentRuntimeId = runtimeIdOf(worker.effectiveConfig?.runtime ?? worker.runtime)
    const runtimeChanged = Boolean(value.runtime) && value.runtime !== currentRuntimeId
    const modelChanged =
      (value.model ?? '').trim() !== (worker.effectiveConfig?.model ?? worker.model ?? '').trim()
    const nameChanged = Boolean(value.name.trim()) && value.name.trim() !== worker.name
    if (nameChanged) patch.name = value.name.trim()
    if (value.runtime) patch.runtime = value.runtime
    patch.model = value.model ?? ''
    if (value.language) patch.language = value.language
    if (value.projectId) patch.defaultProjectId = value.projectId
    const result = await team.configure(worker.id, patch)
    if (!result) throw new Error(team.actionError || '保存失败，请重试。')
    if (result.hotReloaded) {
      savedHint.value = '已热更：运行中的 niuma 已用新配置重启。'
      ui.toast(savedHint.value)
    } else if (runtimeChanged || modelChanged || nameChanged) {
      savedHint.value = `配置已保存；重启 niuma「${worker.name}」后生效（现在重启或等它空下来后重启）。`
      ui.toast('niuma 配置已保存')
      restartAfterSave = worker
    } else {
      savedHint.value = '配置已保存；下一条消息自动生效。'
      ui.toast(savedHint.value)
    }
    closeNiumaDialog()
    await loadTeam(true)
    if (agents.loaded) await agents.load(true)
  } catch (cause) {
    niumaError.value = errorMessage(cause)
  } finally {
    niumaSubmitting.value = false
  }
  if (restartAfterSave) await askNiumaRestartAfterSave(restartAfterSave)
}

/* -------------------------------- lifecycle ----------------------------- */

// SSE reconnect catch-up: reload the config unless the boss has unsaved edits;
// nodes, team and read-only prompt data refresh either way.
watch(
  () => events.resyncEpoch,
  (epoch) => {
    if (!epoch) return
    if (!dirty.value) {
      void load()
    } else {
      void skillsStore.load(true)
      void personaTemplates.load()
      void loadPromptPreview()
    }
    void loadNodesOnce()
    void loadTeam(true)
  },
)

onMounted(() => {
  void load()
  void loadNodesOnce()
  void loadTeam()
  scroller = root.value?.closest<HTMLElement>('.room-body') ?? null
  scroller?.addEventListener('scroll', onScroll, { passive: true })
  onScroll()
})

onBeforeUnmount(() => {
  scroller?.removeEventListener('scroll', onScroll)
})
</script>

<template>
  <div ref="root" class="leader-config settings-shell" data-testid="leader-config-panel" :data-agent-id="props.leaderId">
    <div class="config-head">
      <IconButton data-testid="config-back" label="返回" title="返回上一页" :on-click="handleBack">
        <Icon name="arrow-left" :size="18" />
      </IconButton>
      <div class="config-head-copy">
        <div class="config-title">Leader 配置</div>
      </div>
      <div class="config-actions">
        <Button
          class="config-icon-btn"
          data-testid="config-restart"
          :aria-label="isArchived ? '已归档的 Leader 不可重启' : '重启 Leader'"
          :title="isArchived ? '已归档的 Leader 不可重启' : '重启 Leader（会中断进行中的回复）'"
          :loading="restarting"
          :disabled="loading || restarting || saving || savingSkills || isArchived"
          :on-click="restartLeader"
        ><Icon v-if="!restarting" name="power" :size="18" /></Button>
        <Button
          class="config-icon-btn"
          variant="solid"
          data-testid="config-save"
          aria-label="保存配置"
          title="保存配置"
          :loading="saving"
          :disabled="loading || restarting"
          :on-click="save"
        ><Icon v-if="!saving" name="check" :size="18" /></Button>
      </div>
    </div>

    <p v-if="isArchived" class="config-note config-archived-note" data-testid="config-restart-archived-note">
      该 Leader 已归档，不可重启；如需继续使用，请新建 Leader。
    </p>
    <div v-if="savedHint" class="config-toast" role="status" data-testid="config-feedback">{{ savedHint }}</div>
    <p v-if="error" class="config-error" data-testid="config-error" role="alert">
      {{ error }}
      <Button
        v-if="scheduleRetry"
        size="sm"
        variant="quiet"
        data-testid="config-restart-retry"
        :loading="restarting || Boolean(restartingWorkerId)"
        :on-click="retryScheduledRestart"
      >重试：等空下来后重启</Button>
    </p>
    <p v-if="dirty" class="config-dirty" data-testid="config-dirty">有未保存修改</p>

    <div v-if="loading && !agent" class="setup-skeleton" aria-hidden="true">
      <div class="skeleton-line short"></div>
      <div class="skeleton-line"></div>
      <div class="skeleton-line"></div>
    </div>

    <template v-else>
      <SplitLayout variant="directory">
        <template #index>
          <div class="settings-index" role="navigation" aria-label="配置分区">
            <button
              v-for="section in sections"
              :key="section.id"
              type="button"
              class="settings-link"
              :class="{ active: active === section.id }"
              :data-testid="`config-tab-${section.id}`"
              :aria-current="active === section.id ? 'true' : undefined"
              @click="scrollTo(section.id, section.anchor)"
            >
              <span class="n">{{ section.num }}</span><span>{{ section.label }}</span>
            </button>
          </div>
        </template>

        <div class="settings-content">
          <!-- 00 运行状态 -->
          <section id="cfg-now" class="set-section" data-testid="config-section-now">
            <SectionHeader num="00" title="运行状态" />
            <div class="config-now-card ui-card ui-settings-card">
              <div class="config-now-top">
                <span class="config-now-state" :data-tone="nowStatusDot">
                  <StatusDot :status="nowStatusDot" :label="nowStatusLabel" />
                  <span data-testid="config-now-status">{{ nowStatusLabel }}</span>
                </span>
                <div class="config-now-facts">
                  <div class="config-now-field">
                    <span class="config-now-label">正在做</span>
                    <b class="config-now-value" data-testid="config-now-task" :title="nowTask">{{ nowTask }}</b>
                  </div>
                  <div class="config-now-field" :class="{ 'is-error': Boolean(nowLastError) }">
                    <span class="config-now-label">上次出错</span>
                    <b
                      class="config-now-value"
                      data-testid="config-now-last-error"
                      :class="{ 'config-now-error': Boolean(nowLastError) }"
                      :title="nowLastErrorAt || undefined"
                      :role="nowLastError ? 'alert' : undefined"
                    >{{ nowLastError || '—' }}</b>
                  </div>
                </div>
              </div>
              <p v-if="restartPending" class="config-now-pending" data-testid="config-now-restart-pending" role="status">
                等待空下来后重启：当前回合结束后会自动重启生效；手动停止或重启会取消本次等待。
              </p>
              <div class="config-actions-row config-now-actions">
                <Button
                  data-testid="config-now-stop"
                  :loading="stopping"
                  :disabled="loading || stopping || restarting || resettingSession || saving || isArchived"
                  :on-click="stopLeader"
                >停止</Button>
                <Button
                  data-testid="config-now-restart"
                  :loading="restarting"
                  :disabled="loading || stopping || restarting || resettingSession || saving || isArchived"
                  :on-click="restartLeader"
                >重启</Button>
                <Button
                  data-testid="config-now-reset-session"
                  :loading="resettingSession"
                  :disabled="loading || stopping || restarting || resettingSession || saving || isArchived"
                  :on-click="resetLeaderSession"
                >清空会话</Button>
                <Button
                  v-if="nowLastError"
                  data-testid="config-now-retry"
                  :loading="retryingNow"
                  :disabled="loading || stopping || restarting || resettingSession || retryingNow || saving || isArchived"
                  :on-click="retryNow"
                >{{ retryingNow ? '重试中…' : '重试' }}</Button>
                <Button
                  data-testid="config-now-change-model"
                  :disabled="loading || stopping || restarting || resettingSession || nowChangingModel || saving || isArchived"
                  :on-click="toggleNowModel"
                >{{ nowModelOpen ? '收起换模型' : '换模型' }}</Button>
              </div>
            </div>
            <div v-if="nowModelOpen" class="config-now-model" data-testid="config-now-model-panel">
              <p v-if="nowChangingModel" class="config-node-hint" data-testid="config-now-model-saving">
                正在应用新模型并重启…
              </p>
              <ModelPicker
                input-label="搜索 Leader 当前模型"
                :options="modelOptions"
                :model-value="nowModelValue"
                :source="modelSource"
                :error="modelError"
                :hint="modelHint"
                :retrying="modelsRetrying"
                :reset-key="`now:${leaderNode?.id ?? ''}:${activeRuntime?.id ?? ''}`"
                @update:model-value="changeNowModel"
                @retry="retryModels"
              />
            </div>
          </section>

          <!-- 01 基础 -->
          <section id="cfg-basic" class="set-section" data-testid="config-section-basic">
            <SectionHeader num="01" title="基础" />
            <div class="ui-form-rows">
              <Field layout="row" label="名字">
                <TextInput
                  v-model="nameValue"
                  data-testid="config-name-input"
                  maxlength="120"
                  placeholder="显示名"
                  title="显示名可改；slug id 不可改。"
                />
              </Field>
              <Field layout="row" label="slug">
                <div
                  class="config-readonly-inline mono"
                  data-testid="config-agent-slug"
                  :data-agent-slug="props.leaderId"
                  title="用于 URL / API / 目录。"
                >{{ props.leaderId }}</div>
              </Field>
              <Field layout="row" label="执行节点">
                <div class="node-field-row" title="由创建时选择；启动后只读。">
                  <span class="mono node-inline" :class="'tone-' + nodeMeta.tone" :title="nodeMeta.title">
                    {{ nodeMeta.label }}
                  </span>
                  <span v-if="agent?.nodeId" class="node-state-chip" :class="'tone-' + nodeMeta.tone">
                    <span class="dot"></span>{{ nodeMeta.title.replace('执行节点：', '') }}
                  </span>
                  <span v-if="agent?.nodeId" class="node-id mono" title="节点 ID">{{ agent.nodeId }}</span>
                </div>
              </Field>
              <Field layout="row" label="Runtime">
                <SelectInput
                  v-model="runtimeId"
                  data-testid="config-runtime-select"
                  :disabled="!runtimeOptions.length"
                  title="只列该 leader 所在节点上报的 runtime；修改后需重启该 leader 生效（现在重启或等空下来后重启；切换 runtime 会开启新 session）。"
                >
                  <option v-if="!runtimeOptions.length" value="">所选节点没有上报 runtime</option>
                  <option v-for="item in runtimeOptions" :key="item.id" :value="item.id">
                    {{ item.name }}{{ item.state === 'ready' ? ' · 可用' : item.state === 'missing' ? ' · 未安装' : '' }}
                  </option>
                </SelectInput>
                <span v-if="isInherited('runtime')" class="config-inherit-tag" data-testid="config-inherited-runtime">继承</span>
                <p v-if="leaderNode && !runtimeOptions.length" class="config-node-hint" data-testid="config-no-runtime">
                  所选节点没有上报任何 runtime，不显示其它机器的 runtime。
                </p>
              </Field>
              <Field id="model" layout="row" class="config-model-anchor" label="模型">
                <ModelPicker
                  v-if="modelOptions.length"
                  v-model="modelValue"
                  input-label="搜索 Leader 模型"
                  :options="modelOptions"
                  :source="modelSource"
                  :error="modelError"
                  :hint="modelHint"
                  :retrying="modelsRetrying"
                  :reset-key="`${leaderNode?.id ?? ''}|${activeRuntime?.id ?? ''}`"
                  title="来自该 runtime 的模型候选；留空使用 runtime 默认。"
                  @retry="retryModels"
                />
                <template v-else>
                  <p v-if="modelError" class="config-error" role="alert" data-testid="config-model-error">{{ modelError }}</p>
                  <button
                    v-if="modelError"
                    type="button"
                    class="btn btn-quiet btn-sm"
                    data-testid="config-model-retry"
                    :disabled="modelsRetrying"
                    @click="retryModels"
                  >
                    {{ modelsRetrying ? '重试中…' : '重试获取模型列表' }}
                  </button>
                  <TextInput
                    v-model="modelValue"
                    data-testid="config-model-input"
                    placeholder="runtime 默认（可留空）"
                    title="来自该 runtime 的模型候选；留空使用 runtime 默认。"
                  />
                  <p v-if="modelHint" class="config-node-hint">{{ modelHint }}</p>
                </template>
              </Field>
              <Field layout="row" label="Provider">
                <TextInput
                  v-model="providerValue"
                  data-testid="config-provider-input"
                  placeholder="runtime 默认（可留空）"
                  title="DSH 等可指定 provider；留空使用默认。"
                />
              </Field>
              <Field layout="row" label="工作语言">
                <SelectInput v-model="languageValue" data-testid="config-language-select">
                  <option value="">默认（中文）</option>
                  <option value="zh">中文</option>
                  <option value="en">English</option>
                </SelectInput>
              </Field>
            </div>

            <div
              class="config-readonly"
              title="`继承` 标记来自 GET /agents/{id} 的 inherited 映射；保存即覆盖对应字段的继承值。打开/保存配置不改变 site。"
            >
              <div class="config-readonly-head">工作区绑定（只读）</div>
              <div class="config-readonly-grid">
                <div class="config-readonly-row"><span>工作区</span><b class="mono" data-testid="config-workspace-path" :title="workspace || undefined">{{ workspace || '未绑定工作区（任务分配后生成）' }}</b></div>
                <div class="config-readonly-row"><span>项目</span><b class="mono" data-testid="config-workspace-project">{{ workspaceProject || '—' }}</b></div>
                <div class="config-readonly-row"><span>分支</span><b class="mono" data-testid="config-workspace-branch">{{ branch || '—' }}</b></div>
              </div>
            </div>
          </section>

          <!-- 02 提示词 -->
          <section id="cfg-prompt" class="set-section" data-testid="config-section-prompt">
            <SectionHeader num="02" title="提示词" />
            <div class="prompt-fields">
              <div class="prompt-fixed-head">
                <span class="field-label">固定层（只读）</span>
                <Tag v-if="promptVersion" data-testid="config-prompt-version">{{ promptVersion }}</Tag>
              </div>
              <details class="prompt-layer ui-collapse" data-testid="config-layer-common">
                <summary class="prompt-layer-head"><span>共同提示词</span><Tag>产品固定</Tag></summary>
                <p class="prompt-layer-body">{{ fixedCommon || '共同提示词由产品固定。' }}</p>
              </details>
              <details class="prompt-layer ui-collapse" data-testid="config-layer-role">
                <summary class="prompt-layer-head"><span>角色提示词</span><Tag>产品固定</Tag></summary>
                <p class="prompt-layer-body">{{ fixedRole || '角色提示词由产品固定。' }}</p>
              </details>
              <details class="prompt-layer ui-collapse" data-testid="config-layer-hardrules">
                <summary class="prompt-layer-head"><span>硬规则</span><Tag>产品固定</Tag><Tag>最后注入</Tag></summary>
                <p class="prompt-layer-body">{{ fixedHardRules || '硬规则由产品固定。' }}</p>
              </details>

              <div class="ui-form-rows">
                <Field layout="row" label="人物模板（Persona）">
                  <PersonaTemplatePicker
                    v-model="personaTemplateId"
                    :prompt="prompt"
                    role="leader"
                    test-id="config"
                    show-reapply
                    @apply="applyPersonaTemplate"
                  />
                </Field>

                <Field layout="row" label="Leader 人格（Persona）">
                  <Textarea
                    v-model="prompt"
                    rows="6"
                    data-testid="config-prompt-input"
                    placeholder="留空使用默认人格"
                  />
                </Field>
              </div>
              <p class="config-note" data-testid="config-persona-source">
                生效人格来源：{{ promptPreview ? effectivePersonaSource : (promptPreviewError ? '读取失败' : '加载中…') }}
              </p>
              <p v-if="!prompt.trim() && personaFallbackText" class="config-note" data-testid="config-persona-fallback">
                当前为空，使用「{{ effectivePersonaSource }}」人格。
              </p>
              <details v-if="!prompt.trim() && personaFallbackText" class="config-fallback ui-collapse" data-testid="config-persona-fallback-body">
                <summary>查看回退人格正文（只读）</summary>
                <p>{{ personaFallbackText }}</p>
              </details>
            </div>
          </section>

          <!-- 03 Skills -->
          <section id="cfg-skills" class="set-section" data-testid="config-section-skills">
            <SectionHeader num="03" title="Skills" />
            <ErrorBanner
              v-if="!skillsAvailable || skillsStore.error"
              :message="skillsStore.error || 'Skills 仓库暂不可用'"
              hint="已选 id 会以只读方式保留。"
              :on-retry="() => skillsStore.load(true)"
            />
            <div v-if="skillsStore.loading && !repoSkills.length" class="setup-skeleton" aria-hidden="true">
              <div class="skeleton-line"></div>
              <div class="skeleton-line short"></div>
            </div>
            <SkillChecklist
              v-else
              :skills="repoSkills"
              :model-value="skills"
              :disabled="!skillsAvailable"
              test-id-prefix="leader-skill"
              empty-text="共享仓库暂无条目；请先在设置 → Skills 仓库创建。"
              :on-update="(ids: string[]) => (skills = ids)"
            />
            <div class="config-actions-row">
              <Button
                size="sm"
                variant="solid"
                data-testid="config-skills-save"
                :disabled="!skillsAvailable || !skillsLoaded"
                :loading="savingSkills"
                :on-click="saveSkillsOnly"
              >保存 Skills</Button>
              <Button size="sm" variant="quiet" data-testid="config-skills-manage" :on-click="manageSkillsRepo">管理 skill 仓库</Button>
              <span v-if="skillsHint" class="config-note">{{ skillsHint }}</span>
            </div>
          </section>

          <!-- 04 工具与权限 -->
          <section id="cfg-tools" class="set-section" data-testid="config-section-tools">
            <SectionHeader num="04" title="工具与权限" />
            <div class="config-toggles ui-card ui-card-padded">
              <ListRow variant="setting">
                <div class="ui-row-label">
                  <b>允许创建 niuma<Tag v-if="isInherited('permissions.allowCreateNiuma')">继承</Tag></b>
                  <span class="ui-hint">允许该 leader 招聘、配置和启动 niuma 下属。</span>
                </div>
                <template #trailing>
                  <Switch v-model="permissions.allowCreateNiuma" data-testid="config-allow-create-niuma" aria-label="允许创建 niuma" />
                </template>
              </ListRow>
              <ListRow variant="setting">
                <div class="ui-row-label">
                  <b>同时运行的下属数上限（maxNiuma）<Tag v-if="isInherited('permissions.maxNiuma')">继承</Tag></b>
                  <span class="ui-hint">1–20，默认 5；超出的 niuma 不会被同时启动。</span>
                </div>
                <template #trailing>
                  <TextInput
                    v-model="permissions.maxNiuma"
                    class="config-num-input"
                    type="number"
                    min="1"
                    max="20"
                    data-testid="config-max-niuma"
                    aria-label="同时运行的下属数上限"
                  />
                </template>
              </ListRow>
            </div>
          </section>

          <!-- 05 团队 -->
          <section id="cfg-team" class="set-section team-panel" data-testid="team-panel" :data-leader-id="props.leaderId">
            <SectionHeader num="05" title="团队" />

            <ErrorBanner v-if="teamError" :message="teamError" :on-retry="() => loadTeam(true)" />
            <p v-if="team.actionError" class="config-error" data-testid="team-error" role="alert">{{ team.actionError }}</p>

            <div v-if="teamLoading && !workers.length" class="team-skeleton" aria-hidden="true">
              <div class="skeleton-line short"></div>
              <div class="skeleton-line"></div>
            </div>

            <EmptyState
              v-else-if="!workers.length"
              data-testid="team-empty"
              title="还没有 niuma"
              description="niuma 由 leader 招聘；招聘后会出现在这里，可查看状态和配置。"
            />

            <div v-else class="team-list">
              <article
                v-for="worker in workers"
                :key="worker.id"
                class="niuma-row"
                data-testid="niuma-row"
                :data-agent-id="worker.id"
                :data-niuma-id="worker.id"
                :data-agent-slug="worker.id"
                :data-status="worker.status"
              >
                <Avatar :name="worker.name" :seed="worker.id" size="md" />
                <div class="niuma-main">
                  <div class="niuma-top">
                    <span class="niuma-name">{{ worker.name }}</span>
                    <span class="niuma-slug mono" data-testid="niuma-slug">{{ worker.id }}</span>
                    <Tag>niuma</Tag>
                    <span class="niuma-status" :data-status="displayStatus(worker)">
                      <StatusDot :status="workerDot(worker)" :label="workerStatusLabel(worker)" />
                      <span>{{ workerStatusLabel(worker) }}</span>
                    </span>
                    <Tag v-if="worker.restartPending" data-testid="niuma-restart-pending">等待空下来后重启</Tag>
                  </div>
                  <div class="niuma-meta-line">
                    <RuntimeBadge :runtime="worker.runtime" :model="worker.model" tone="niuma" />
                    <span class="niuma-node mono" :title="worker.nodeId ? `节点 ID：${worker.nodeId}` : undefined">{{ workerNode(worker).label }}</span>
                    <span v-if="workerSite(worker)" class="mono">site: {{ workerSite(worker) }}</span>
                  </div>
                  <div class="niuma-meta-line">
                    <span class="niuma-task" data-testid="niuma-task">{{ worker.currentTask ? `当前任务：${worker.currentTask}` : '暂无任务' }}</span>
                    <span v-if="worker.effectiveConfig?.language" class="mono">
                      语言：{{ worker.effectiveConfig.language === 'en' ? 'English' : worker.effectiveConfig.language === 'zh' ? '中文' : worker.effectiveConfig.language }}
                    </span>
                  </div>
                  <div v-if="worker.workspace || worker.workspaceBinding?.path" class="niuma-meta-line">
                    <span class="niuma-workspace mono" :title="worker.workspaceBinding?.path || worker.workspace">
                      workspace：{{ worker.workspaceBinding?.path || worker.workspace }}
                      <template v-if="worker.branch || worker.workspaceBinding?.branch">
                        · branch：{{ worker.branch || worker.workspaceBinding?.branch }}
                      </template>
                    </span>
                  </div>
                  <div class="niuma-skill-chips">
                    <Tag v-for="name in workerSkillNames(worker)" :key="name">{{ name }}</Tag>
                    <span v-if="!workerSkillNames(worker).length" class="niuma-skill-empty">未选择 skill</span>
                  </div>
                </div>
                <div class="niuma-actions">
                  <Button
                    v-if="canStart(worker)"
                    size="sm"
                    data-testid="niuma-start"
                    :loading="team.actingId === worker.id"
                    :on-click="() => startWorker(worker)"
                  >启动</Button>
                  <IconButton
                    v-if="canStop(worker)"
                    class="niuma-icon-btn"
                    data-testid="niuma-stop"
                    label="停止"
                    title="停止"
                    :disabled="team.actingId === worker.id"
                    :on-click="() => stopWorker(worker)"
                  >
                    <Icon :name="team.actingId === worker.id ? 'spinner' : 'power'" :size="15" />
                  </IconButton>
                  <Button
                    size="sm"
                    variant="quiet"
                    data-testid="niuma-restart"
                    :loading="restartingWorkerId === worker.id"
                    :disabled="Boolean(restartingWorkerId) || team.actingId === worker.id || team.savingId === worker.id"
                    :on-click="() => restartWorker(worker)"
                  >重启</Button>
                  <Button
                    size="sm"
                    variant="quiet"
                    data-testid="niuma-config"
                    :on-click="() => openEditNiuma(worker)"
                  >配置</Button>
                </div>
              </article>
            </div>

          </section>
        </div>
      </SplitLayout>
    </template>

    <NiumaDialog
      v-if="niumaDialogOpen"
      :member="editingWorker"
      :runtimes="meta.runtimes"
      :projects="projectOptions.map((p) => ({ id: p.id, name: p.name }))"
      :skills="repoSkills"
      :submitting="niumaSubmitting"
      :error="niumaError"
      :on-close="closeNiumaDialog"
      :on-submit="submitNiuma"
    />
  </div>
</template>

<style scoped>
.config-head-copy { flex: 1; min-width: 0; }
.config-icon-btn {
  width: 32px;
  height: 32px;
  padding: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0;
}
.config-icon-btn :deep(svg) { display: block; flex: 0 0 auto; }
.config-icon-btn :deep(.btn-spinner) { margin-right: 0; }
.config-actions { flex-wrap: wrap; justify-content: flex-end; row-gap: var(--space-1); }
.config-archived-note { margin: 0 0 var(--space-2); }
.config-error { margin: 0 0 var(--space-2); color: var(--red); font-size: var(--font-size-sm); line-height: var(--line-height-relaxed); }
.config-dirty { margin: 0 0 var(--space-2); font-family: var(--mono); font-size: var(--font-size-2xs); color: var(--amber); }
.config-inherit-tag { display: inline-block; margin-left: var(--space-1-5); font-family: var(--mono); font-size: var(--font-size-8); color: var(--amber); border: 1px solid var(--amber); border-radius: var(--radius-xs); padding: 0 var(--space-0-75); vertical-align: 1px; }
.config-readonly-inline { font-family: var(--mono); font-size: var(--font-size-md); line-height: 36px; color: var(--ink-2); }
.node-id { font-size: var(--font-size-10-5); color: var(--muted); overflow-wrap: anywhere; }
.config-actions-row { display: flex; align-items: center; gap: var(--space-2-5); margin-top: var(--space-3); flex-wrap: wrap; }
.config-now-card { overflow: hidden; }
.config-now-top { display: flex; align-items: flex-start; gap: var(--space-4); padding: var(--space-3) var(--space-3-5); }
.config-now-pending { margin: 0; padding: var(--space-1-5) var(--space-3-5); border-top: 1px solid var(--hair); background: var(--sheet-2); color: var(--copper-ink); font-size: var(--font-size-sm); line-height: var(--line-height-relaxed); }
.config-now-state { display: inline-flex; align-items: center; gap: var(--space-1-5); flex: 0 0 auto; padding: var(--space-1) var(--space-2); border: 1px solid var(--hair); border-radius: var(--radius-pill); background: var(--sheet-2); font-size: var(--font-size-sm); font-weight: var(--font-weight-medium); color: var(--ink-2); white-space: nowrap; }
.config-now-state[data-tone='busy'] { color: var(--copper-ink); border-color: var(--copper); }
.config-now-state[data-tone='off'] { color: var(--muted); }
.config-now-facts { flex: 1; min-width: 0; display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: var(--space-2) var(--space-5); }
.config-now-field { display: grid; gap: var(--space-0-75); min-width: 0; }
.config-now-label { font-family: var(--mono); font-size: var(--font-size-8-5); letter-spacing: .04em; color: var(--muted); }
.config-now-value { font-size: var(--font-size-md); font-weight: var(--font-weight-medium); color: var(--ink); overflow-wrap: anywhere; }
.config-now-field.is-error .config-now-value { color: var(--red); }
.config-now-error { color: var(--red); }
.config-actions-row.config-now-actions { margin-top: 0; padding: var(--space-2) var(--space-3-5); border-top: 0; background: var(--sheet-2); border-radius: 0 0 var(--settings-radius, 10px) var(--settings-radius, 10px); gap: var(--space-1-5); }
.config-now-model { margin-top: var(--space-2-5); display: grid; gap: var(--space-2); max-width: 460px; }
.config-model-anchor { min-width: 0; }
.prompt-fixed-head { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; }
.prompt-layer-head { margin: 0; }
.prompt-fields :deep(.ui-field__hint) { white-space: normal; }
.config-fallback summary { font-size: var(--font-size-sm); font-weight: var(--font-weight-medium); color: var(--muted); }
.config-toggles { display: grid; }
.config-toggles :deep(.ui-row__main) { min-width: 0; }
.config-toggles :deep(.ui-row-label b) { display: inline-flex; align-items: center; gap: var(--space-1-5); font-size: var(--font-size-12-5); font-weight: var(--font-weight-medium); }
.config-num-input { width: 88px; }
.team-list { display: grid; gap: var(--space-2); }
.niuma-row {
  display: grid;
  grid-template-columns: 28px minmax(0, 1fr) auto;
  gap: var(--space-2-5);
  align-items: start;
  padding: var(--space-2-5) var(--space-3);
  border: 1px solid var(--hair);
  border-radius: var(--settings-radius, 10px);
  background: var(--sheet);
}
.niuma-row:hover { border-color: var(--hair-strong); }
.niuma-main { min-width: 0; display: grid; gap: var(--space-1); }
.niuma-top { display: flex; align-items: center; gap: var(--space-1-5); flex-wrap: wrap; min-width: 0; }
.niuma-name { font-size: var(--font-size-lg); font-weight: var(--font-weight-medium); }
.niuma-slug { font-size: var(--font-size-8-5); color: var(--muted); }
.niuma-status { display: inline-flex; align-items: center; gap: var(--space-1); margin-left: auto; font-family: var(--mono); font-size: var(--font-size-8-5); color: var(--muted); white-space: nowrap; }
.niuma-meta-line { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-2); font-size: var(--font-size-9-5); color: var(--muted); align-items: center; }
.niuma-node { color: var(--muted); }
.niuma-task { font-size: var(--font-size-10-5); color: var(--ink-2); }
.niuma-workspace { font-size: var(--font-size-9-5); color: var(--muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 100%; }
.niuma-skill-chips { display: flex; flex-wrap: wrap; gap: var(--space-1); align-items: center; }
.niuma-skill-empty { font-size: var(--font-size-9-5); color: var(--muted); }
.niuma-actions { display: flex; gap: var(--space-1); flex-wrap: wrap; justify-content: flex-end; align-items: center; }
.niuma-icon-btn { width: 28px; height: 28px; }
.team-skeleton { display: grid; gap: var(--space-2); }
.team-panel { scroll-margin-top: var(--space-6); }
@media (max-width: 720px) {
  .config-now-top { flex-direction: column; gap: var(--space-2-5); }
  .config-now-facts { grid-template-columns: 1fr; }
  .niuma-row { grid-template-columns: 28px minmax(0, 1fr); }
  .niuma-actions { grid-column: 1 / -1; justify-content: flex-start; }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .config-inherit-tag,
  .node-id,
  .config-now-label,
  .niuma-slug,
  .niuma-status,
  .niuma-meta-line,
  .niuma-task,
  .niuma-workspace,
  .niuma-skill-empty {
    font-size: 11px;
  }
}
</style>
