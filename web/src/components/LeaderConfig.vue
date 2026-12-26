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
  createAgent,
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
import Button from './ui/Button.vue'
import EmptyState from './ui/EmptyState.vue'
import ErrorBanner from './ui/ErrorBanner.vue'
import Field from './ui/Field.vue'
import ModelPicker from './ui/ModelPicker.vue'
import ListRow from './ui/ListRow.vue'
import SectionHeader from './ui/SectionHeader.vue'
import SelectInput from './ui/SelectInput.vue'
import SkillChecklist from './ui/SkillChecklist.vue'
import SplitLayout from './ui/SplitLayout.vue'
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
  { id: 'now', anchor: 'cfg-now', hash: 'now', num: '00', label: '现在', title: '现在' },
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
const skillsHint = ref('')
const detail = ref<AgentDetail | null>(null)
const nodes = ref<ExecutionNode[]>([])

const agent = computed<Agent | undefined>(() => detail.value?.agent ?? agents.byId.get(props.leaderId))
const isArchived = computed(() => (agent.value?.statusRaw ?? '').toLowerCase() === 'archived')
const agentStatusText = computed(() => {
  const current = agent.value
  if (!current) return ''
  return isArchived.value ? '已归档' : agentStatusLabel(current)
})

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
const worktree = computed(() => detail.value?.worktree ?? agent.value?.worktree ?? workspace.value)
const branch = computed(() => detail.value?.branch ?? workspaceBinding.value?.branch ?? agent.value?.branch ?? '')
const currentRoomId = computed(() => detail.value?.currentRoomId ?? agent.value?.currentRoomId ?? '')
const nodeMeta = computed(() => nodeMetaFor(nodes.value, agent.value?.nodeId))
const siteLabel = computed(() => sites.siteLabelOf(props.leaderId))
const nowTask = computed(() => {
  const current = agent.value
  if (!current) return '—'
  if (current.currentTask && current.currentTaskId) return `${current.currentTask}（${current.currentTaskId}）`
  return current.currentTask || current.currentTaskId || '—'
})
const nowNode = computed(() => {
  const id = agent.value?.nodeId
  if (!id) return '—'
  return leaderNode.value?.name ? `${leaderNode.value.name}（${id}）` : id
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
    else if (needsRestart) savedHint.value = '配置已保存；下次启动/重启该 leader 生效（停止 → 启动）。'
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

async function askRestartAfterSave(): Promise<void> {
  if (restarting.value || isArchived.value) return
  const result = await ui.confirm({
    title: '保存成功，需要重启才生效',
    body: 'Runtime、模型、节点或名称修改需要重启 Leader 才会生效。现在重启，还是等它空下来？',
    confirmLabel: '现在重启',
    cancelLabel: '等它空下来',
    confirmTestId: 'config-save-restart-confirm',
    cancelTestId: 'config-save-restart-cancel',
  })
  if (!result.ok) {
    savedHint.value = '配置已保存；等 Leader 空下来后重启生效。'
    return
  }
  await performRestart()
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
const niumaDialogMode = ref<'create' | 'edit'>('create')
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
  if ((site.room?.kind ?? '').toLowerCase() === 'office') {
    return `${agent.value?.name || props.leaderId} office room`
  }
  return sites.siteLabelOf(worker.id)
}

function workerStatusLabel(worker: Agent): string {
  return agentStatusLabel({ ...worker, status: displayStatus(worker) })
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

async function startWorker(worker: Agent): Promise<void> {
  const updated = await team.start(worker.id)
  if (!updated && team.actionError) ui.toast(`启动失败：${team.actionError}`, 'error')
}
async function stopWorker(worker: Agent): Promise<void> {
  const updated = await team.stop(worker.id)
  if (!updated && team.actionError) ui.toast(`停止失败：${team.actionError}`, 'error')
}

function openCreateNiuma(): void {
  niumaDialogMode.value = 'create'
  editingWorker.value = null
  niumaError.value = ''
  niumaDialogOpen.value = true
}

async function openEditNiuma(worker: Agent): Promise<void> {
  niumaError.value = ''
  try {
    await team.loadDetails(props.leaderId, true)
  } catch {
    // best effort
  }
  editingWorker.value = team.workersFor(props.leaderId).find((item) => item.id === worker.id) ?? worker
  niumaDialogMode.value = 'edit'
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
  try {
    if (niumaDialogMode.value === 'create') {
      const created = await createAgent({
        role: 'niuma',
        leaderId: props.leaderId,
        name: value.name.trim() || undefined,
        runtime: value.runtime ?? '',
        model: value.model || undefined,
        nodeId: value.nodeId || undefined,
        prompt: value.prompt,
        skills: value.skills,
        inheritLeaderConfig: value.inheritLeaderConfig,
        language: value.language || undefined,
        defaultProjectId: value.projectId || undefined,
      })
      ui.toast(`niuma「${created.name}」已创建（id: ${created.id}）`)
    } else if (editingWorker.value) {
      const worker = editingWorker.value
      const patch: Record<string, unknown> = {
        prompt: value.prompt,
        inheritLeaderConfig: value.inheritLeaderConfig,
        skills: value.skills,
      }
      if (value.name.trim() && value.name.trim() !== worker.name) patch.name = value.name.trim()
      if (value.runtime) patch.runtime = value.runtime
      patch.model = value.model ?? ''
      if (value.language) patch.language = value.language
      if (value.projectId) patch.defaultProjectId = value.projectId
      const result = await team.configure(worker.id, patch)
      if (!result) throw new Error(team.actionError || '保存失败，请重试。')
      if (result.hotReloaded) ui.toast('已热更：运行中的 niuma 已用新配置重启')
      else ui.toast('已保存，下一次启动生效')
    }
    closeNiumaDialog()
    await loadTeam(true)
    if (agents.loaded) await agents.load(true)
  } catch (cause) {
    niumaError.value = errorMessage(cause)
  } finally {
    niumaSubmitting.value = false
  }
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
  <div ref="root" class="leader-config" data-testid="leader-config-panel" :data-agent-id="props.leaderId">
    <div class="config-head">
      <div>
        <div class="config-title">Leader 配置</div>
        <div class="config-sub">
          <span>{{ agent?.name || props.leaderId }}</span>
          <span
            v-if="agent"
            class="config-status"
            :data-status="isArchived ? 'archived' : agent.status"
            data-testid="config-agent-status"
          >{{ agentStatusText }}</span>
        </div>
      </div>
      <div class="config-actions">
        <Button data-testid="config-cancel" :on-click="handleBack">取消</Button>
        <Button
          data-testid="config-restart"
          :loading="restarting"
          :disabled="loading || restarting || saving || savingSkills || isArchived"
          :title="isArchived ? '已归档的 Leader 不可重启' : '重启 Leader（会中断进行中的回复）'"
          :on-click="restartLeader"
        >重启</Button>
        <Button
          variant="solid"
          data-testid="config-save"
          :loading="saving"
          :disabled="loading || restarting"
          :on-click="save"
        >保存</Button>
      </div>
    </div>

    <p v-if="isArchived" class="config-note config-archived-note" data-testid="config-restart-archived-note">
      该 Leader 已归档，不可重启；如需继续使用，请新建 Leader。
    </p>
    <div v-if="savedHint" class="config-toast" role="status" data-testid="config-feedback">{{ savedHint }}</div>
    <p v-if="error" class="config-error" data-testid="config-error" role="alert">{{ error }}</p>
    <p v-if="dirty" class="config-dirty" data-testid="config-dirty">有未保存修改</p>

    <div v-if="loading && !agent" class="setup-skeleton" aria-hidden="true">
      <div class="skeleton-line short"></div>
      <div class="skeleton-line"></div>
      <div class="skeleton-line"></div>
    </div>

    <template v-else>
      <SplitLayout variant="directory">
        <template #index>
          <div class="settings-index">
            <div class="nav-label">配置</div>
            <button
              v-for="section in sections"
              :key="section.id"
              type="button"
              class="split-link"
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
          <!-- 00 现在 -->
          <section id="cfg-now" class="set-section" data-testid="config-section-now">
            <SectionHeader num="00" title="现在" />
            <div class="config-now-grid">
              <div class="config-now-item">
                <span class="field-label">正在做</span>
                <b data-testid="config-now-task">{{ nowTask }}</b>
              </div>
              <div class="config-now-item">
                <span class="field-label">跑在哪台机器</span>
                <b data-testid="config-now-node">{{ nowNode }}</b>
              </div>
              <div class="config-now-item config-now-item--error" :class="{ 'is-error': Boolean(nowLastError) }">
                <span class="field-label">上次出错</span>
                <b
                  data-testid="config-now-last-error"
                  :class="{ 'config-now-error': Boolean(nowLastError) }"
                  :title="nowLastErrorAt || undefined"
                  :role="nowLastError ? 'alert' : undefined"
                >{{ nowLastError || '—' }}</b>
              </div>
            </div>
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
            <div v-if="nowModelOpen" class="config-now-model" data-testid="config-now-model-panel">
              <p v-if="nowChangingModel" class="config-node-hint" data-testid="config-now-model-saving">
                正在应用新模型并重启…
              </p>
              <ModelPicker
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
            <div class="form-grid">
              <Field label="名字" hint="显示名可改；slug id 不可改。">
                <TextInput v-model="nameValue" data-testid="config-name-input" maxlength="120" placeholder="显示名" />
              </Field>
              <Field label="slug" hint="用于 URL / API / 目录。">
                <div class="config-readonly-inline mono" data-testid="config-agent-slug" :data-agent-slug="props.leaderId">{{ props.leaderId }}</div>
              </Field>
              <Field class="config-node-field" label="执行节点" hint="由创建时选择；启动后只读。">
                <div class="node-field-row">
                  <span class="mono node-inline" :class="'tone-' + nodeMeta.tone" :title="nodeMeta.title">
                    {{ nodeMeta.label }}
                  </span>
                  <span v-if="agent?.nodeId" class="node-state-chip" :class="'tone-' + nodeMeta.tone">
                    <span class="dot"></span>{{ nodeMeta.title.replace('执行节点：', '') }}
                  </span>
                </div>
              </Field>
              <Field label="Runtime" hint="只列该 leader 所在节点上报的 runtime；修改后下次启动/重启该 leader 生效（切换 runtime 会开启新 session）。">
                <SelectInput v-model="runtimeId" data-testid="config-runtime-select" :disabled="!runtimeOptions.length">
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
              <div id="model" class="config-model-anchor">
                <Field label="模型" hint="来自该 runtime 的模型候选；留空使用 runtime 默认。">
                <ModelPicker
                  v-if="modelOptions.length"
                  v-model="modelValue"
                  :options="modelOptions"
                  :source="modelSource"
                  :error="modelError"
                  :hint="modelHint"
                  :retrying="modelsRetrying"
                  :reset-key="`${leaderNode?.id ?? ''}|${activeRuntime?.id ?? ''}`"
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
                  <TextInput v-model="modelValue" data-testid="config-model-input" placeholder="runtime 默认（可留空）" />
                  <p v-if="modelHint" class="config-node-hint">{{ modelHint }}</p>
                </template>
                </Field>
              </div>
              <Field label="Provider" hint="DSH 等可指定 provider；留空使用默认。">
                <TextInput v-model="providerValue" data-testid="config-provider-input" placeholder="runtime 默认（可留空）" />
              </Field>
              <Field label="工作语言">
                <SelectInput v-model="languageValue" data-testid="config-language-select">
                  <option value="">默认（中文）</option>
                  <option value="zh">中文</option>
                  <option value="en">English</option>
                </SelectInput>
              </Field>
              <Field label="继承上级配置">
                <Switch v-model="inheritLeaderConfig" data-testid="config-inherit-toggle" />
              </Field>
            </div>

            <div class="config-readonly">
              <div class="config-readonly-row"><span>workspace</span><b class="mono" data-testid="config-workspace-path">{{ workspace || '未绑定工作区（任务分配后生成）' }}</b></div>
              <div class="config-readonly-row"><span>projectId</span><b class="mono" data-testid="config-workspace-project">{{ workspaceProject || '—' }}</b></div>
              <div class="config-readonly-row"><span>worktree</span><b class="mono">{{ worktree || '未绑定工作区' }}</b></div>
              <div class="config-readonly-row"><span>branch</span><b class="mono" data-testid="config-workspace-branch">{{ branch || '—' }}</b></div>
              <div class="config-readonly-row"><span>当前活跃房间（只读）</span><b class="mono">{{ currentRoomId || '—' }}</b></div>
              <div class="config-readonly-row"><span>site（只读）</span><b class="mono">{{ siteLabel ? `site: ${siteLabel}` : '—' }}</b></div>
              <p class="config-note">`继承` 标记来自 GET /agents/{id} 的 inherited 映射；保存即覆盖对应字段的继承值。打开/保存配置不改变 site。</p>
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
              <p class="config-note">
                共同提示词、角色提示词、硬规则由产品固定并始终注入，不能在此编辑或删除；下方只编辑该 leader 的人格。
              </p>
              <div class="prompt-layer" data-testid="config-layer-common">
                <div class="prompt-layer-head"><span>共同提示词</span><Tag>产品固定</Tag></div>
                <p>{{ fixedCommon || '共同提示词由产品固定。' }}</p>
              </div>
              <div class="prompt-layer" data-testid="config-layer-role">
                <div class="prompt-layer-head"><span>角色提示词</span><Tag>产品固定</Tag></div>
                <p>{{ fixedRole || '角色提示词由产品固定。' }}</p>
              </div>
              <div class="prompt-layer" data-testid="config-layer-hardrules">
                <div class="prompt-layer-head"><span>硬规则</span><Tag>产品固定</Tag><Tag>最后注入</Tag></div>
                <p>{{ fixedHardRules || '硬规则由产品固定。' }}</p>
              </div>

              <Field
                label="人物模板（Persona）"
                hint="选择模板会把人格正文填入下方输入框，可继续修改；修改后仍记录来源模板。内置模板只读，可另存为我的模板。"
              >
                <PersonaTemplatePicker
                  v-model="personaTemplateId"
                  :prompt="prompt"
                  role="leader"
                  test-id="config"
                  show-reapply
                  @apply="applyPersonaTemplate"
                />
              </Field>

              <Field
                label="Leader 人格（Persona）"
                hint="只对该 leader 生效；固定层（共同提示词、角色提示词、硬规则）始终由平台注入。保存后下一条消息自动生效。留空时按关联模板或默认人格回退。"
              >
                <Textarea
                  v-model="prompt"
                  rows="6"
                  data-testid="config-prompt-input"
                  placeholder="从上方模板预填，或写这套 Leader 的人格；留空则使用默认人格。"
                />
              </Field>
              <p class="config-note" data-testid="config-persona-source">
                已保存状态生效人格来源：{{ promptPreview ? effectivePersonaSource : (promptPreviewError ? '读取失败（保存后仍按配置生效）' : '加载中…') }}
              </p>
              <p v-if="!prompt.trim() && personaFallbackText" class="config-note" data-testid="config-persona-fallback">
                当前人格输入为空：实际会回退使用「{{ effectivePersonaSource }}」人格；保持空输入，下一条消息自动按回退人格生效。
              </p>
              <details v-if="!prompt.trim() && personaFallbackText" class="config-fallback" data-testid="config-persona-fallback-body">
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
            <div class="config-toggles">
              <ListRow variant="setting">
                <div class="switch-copy">
                  <b>允许创建 niuma<Tag v-if="isInherited('permissions.allowCreateNiuma')">继承</Tag></b>
                </div>
                <template #trailing>
                  <Switch v-model="permissions.allowCreateNiuma" data-testid="config-allow-create-niuma" />
                </template>
              </ListRow>
              <ListRow variant="setting">
                <div class="switch-copy">
                  <b>允许工作区操作（git/worktree）<Tag v-if="isInherited('permissions.workspaceAccess')">继承</Tag></b>
                </div>
                <template #trailing>
                  <Switch v-model="permissions.workspaceAccess" data-testid="config-workspace-access" />
                </template>
              </ListRow>
              <ListRow variant="setting">
                <div class="switch-copy">
                  <b>允许网络访问<Tag v-if="isInherited('permissions.networkAccess')">继承</Tag></b>
                </div>
                <template #trailing>
                  <Switch v-model="permissions.networkAccess" data-testid="config-network-access" />
                </template>
              </ListRow>
              <ListRow variant="setting">
                <div class="switch-copy">
                  <b>同时运行的下属数上限（maxNiuma）<Tag v-if="isInherited('permissions.maxNiuma')">继承</Tag></b>
                </div>
                <template #trailing>
                  <TextInput
                    v-model="permissions.maxNiuma"
                    class="config-num-input"
                    type="number"
                    min="1"
                    max="20"
                    data-testid="config-max-niuma"
                  />
                </template>
              </ListRow>
            </div>
            <p class="config-note">权限只影响该 leader，不改变平台安全边界。</p>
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
              description="niuma 由 leader 招聘，或由你在下面创建。"
            >
              <Button size="sm" variant="solid" data-testid="niuma-create" :on-click="openCreateNiuma">＋ 创建 niuma</Button>
            </EmptyState>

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
                <div class="niuma-main">
                  <div class="niuma-top">
                    <span class="niuma-name">{{ worker.name }}</span>
                    <span class="niuma-slug mono" data-testid="niuma-slug">{{ worker.id }}</span>
                    <Tag>niuma</Tag>
                    <span class="niuma-status" :data-status="displayStatus(worker)">{{ workerStatusLabel(worker) }}</span>
                  </div>
                  <div class="niuma-meta-line">
                    <span class="mono">{{ worker.runtime }}</span>
                    <span v-if="worker.model" class="mono">· {{ worker.model }}</span>
                    <span class="mono">· {{ workerNode(worker).label }}</span>
                    <span v-if="workerSite(worker)" class="mono">· site: {{ workerSite(worker) }}</span>
                    <span v-if="displayStatus(worker) === 'unreplied'" class="niuma-unreplied">未回复</span>
                  </div>
                  <div class="niuma-skill-chips">
                    <Tag v-for="name in workerSkillNames(worker)" :key="name">{{ name }}</Tag>
                    <span v-if="!workerSkillNames(worker).length" class="config-note">未选择 skill</span>
                  </div>
                  <div v-if="worker.currentTask" class="niuma-task">当前任务：{{ worker.currentTask }}</div>
                  <div v-if="worker.workspace || worker.workspaceBinding?.path" class="niuma-task mono">
                    workspace：{{ worker.workspaceBinding?.path || worker.workspace }}
                    <template v-if="worker.branch || worker.workspaceBinding?.branch">
                      · branch：{{ worker.branch || worker.workspaceBinding?.branch }}
                    </template>
                  </div>
                  <div v-if="worker.effectiveConfig?.language" class="niuma-task mono">
                    语言：{{ worker.effectiveConfig.language === 'en' ? 'English' : worker.effectiveConfig.language === 'zh' ? '中文' : worker.effectiveConfig.language }}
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
                  <Button
                    v-if="canStop(worker)"
                    size="sm"
                    variant="quiet"
                    data-testid="niuma-stop"
                    :loading="team.actingId === worker.id"
                    :on-click="() => stopWorker(worker)"
                  >停止</Button>
                  <Button
                    size="sm"
                    variant="quiet"
                    data-testid="niuma-config"
                    :on-click="() => openEditNiuma(worker)"
                  >配置</Button>
                </div>
              </article>
            </div>

            <div v-if="workers.length" class="config-actions-row">
              <Button size="sm" data-testid="niuma-create" :on-click="openCreateNiuma">＋ 创建 niuma</Button>
              <span class="config-note">默认节点：{{ nodeMeta.label }}</span>
            </div>
          </section>
        </div>
      </SplitLayout>
    </template>

    <NiumaDialog
      v-if="niumaDialogOpen"
      :mode="niumaDialogMode"
      :member="editingWorker"
      :leader-id="props.leaderId"
      :leader-name="agent?.name"
      :leader-node-id="agent?.nodeId"
      :leader-runtime="runtimeId"
      :leader-model="modelValue"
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
/* Shared Switch exposes aria-checked; the prototype `.switch.on` only exists in
   app.css — make the on state visible in the config page and niuma dialog. */
.leader-config :deep(.switch[aria-checked='true']) {
  background: var(--copper);
  border-color: var(--copper);
}
.leader-config :deep(.switch[aria-checked='true'])::after {
  left: 16px;
  background: var(--sheet);
}
.config-sub { display: flex; align-items: center; flex-wrap: wrap; gap: var(--space-1); font-family: var(--mono); font-size: 9.5px; color: var(--muted); margin-top: var(--space-0-5); }
.config-status { border: 1px solid var(--hair); border-radius: 999px; padding: 0 var(--space-1-5); font-size: 8.5px; line-height: 1.6; }
.config-status[data-status='error'] { color: var(--red); border-color: var(--red); }
.config-status[data-status='archived'] { color: var(--amber); border-color: var(--amber); }
.config-actions { flex-wrap: wrap; justify-content: flex-end; row-gap: var(--space-1); }
.config-archived-note { margin: 0 0 var(--space-2); }
.config-error { margin: 0 0 var(--space-2); color: var(--red); font-size: 11px; line-height: 1.6; }
.config-dirty { margin: 0 0 var(--space-2); font-family: var(--mono); font-size: 9px; color: var(--amber); }
.config-inherit-tag { display: inline-block; margin-top: var(--space-0-5); font-family: var(--mono); font-size: 8px; color: var(--amber); border: 1px solid var(--amber); border-radius: 3px; padding: 0 3px; }
.config-readonly { margin-top: var(--space-3); padding: var(--space-2-5) var(--space-3); border: 1px solid var(--hair); border-radius: 8px; background: var(--sheet-2); display: grid; gap: var(--space-1-5); }
.config-readonly-row { display: flex; justify-content: space-between; gap: var(--space-4); font-size: 11px; }
.config-readonly-row span { color: var(--muted); }
.config-readonly-row b { font-weight: 500; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.config-readonly-inline { font-size: 11px; line-height: 38px; color: var(--ink-2); }
.config-actions-row { display: flex; align-items: center; gap: var(--space-2-5); margin-top: var(--space-3); flex-wrap: wrap; }
.config-now-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: var(--space-2-5); }
.config-now-item { display: grid; gap: var(--space-1); border: 1px solid var(--hair); border-radius: var(--radius-sm); padding: var(--space-2-5); min-width: 0; }
.config-now-item b { font-size: 12.5px; font-weight: 500; overflow-wrap: anywhere; }
.config-now-item--error.is-error { border-color: var(--red); }
.config-now-error { color: var(--red); }
.config-now-actions { margin-top: var(--space-2-5); }
.config-now-model { margin-top: var(--space-2-5); display: grid; gap: var(--space-2); max-width: 460px; }
.config-model-anchor { min-width: 0; }
.prompt-fixed-head { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; }
.prompt-fields .prompt-layer p { white-space: pre-wrap; overflow-wrap: anywhere; }
.prompt-fields .ui-field__hint { white-space: normal; }
.config-fallback { border: 1px dashed var(--hair-strong); border-radius: 6px; padding: var(--space-2) var(--space-2-5); background: var(--sheet-2); }
.config-fallback summary { cursor: pointer; font-size: 10.5px; color: var(--muted); }
.config-fallback p { margin: var(--space-1-5) 0 0; white-space: pre-wrap; overflow-wrap: anywhere; font-size: 11px; line-height: 1.65; color: var(--ink-2); }
.config-toggles { display: grid; }
.config-num-input { width: 84px; }
.config-toggles :deep(.ui-row__main) { min-width: 0; }
.config-toggles :deep(.switch-copy b) { display: inline-flex; align-items: center; gap: var(--space-1-5); }
.team-list { display: grid; gap: var(--space-2); }
.niuma-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: var(--space-2-5);
  align-items: start;
  padding: var(--space-2-5) var(--space-3);
  border: 1px solid var(--hair);
  border-radius: 8px;
  background: var(--sheet);
}
.niuma-main { min-width: 0; display: grid; gap: var(--space-1); }
.niuma-top { display: flex; align-items: center; gap: var(--space-1-5); flex-wrap: wrap; min-width: 0; }
.niuma-name { font-size: 13px; font-weight: 500; }
.niuma-slug { font-size: 8.5px; color: var(--muted); }
.niuma-status { font-family: var(--mono); font-size: 8.5px; color: var(--muted); }
.niuma-meta-line { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-1-5); font-size: 9.5px; color: var(--muted); align-items: baseline; }
.niuma-skill-chips { display: flex; flex-wrap: wrap; gap: var(--space-1); }
.niuma-task { font-size: 10.5px; color: var(--ink-2); }
.niuma-unreplied { color: var(--amber); border: 1px solid var(--amber); border-radius: 3px; padding: 0 4px; font-size: 8.5px; }
.niuma-actions { display: flex; gap: var(--space-1); flex-wrap: wrap; justify-content: flex-end; }
.team-skeleton { display: grid; gap: var(--space-2); }
.team-panel { scroll-margin-top: var(--space-6); }
@media (max-width: 720px) {
  .niuma-row { grid-template-columns: 1fr; }
  .niuma-actions { justify-content: flex-start; }
}
</style>
