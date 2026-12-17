<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ApiError, errorMessage } from '../api/client'
import { patchAgentConfig, suggestAgentName } from '../api/agents'
import { listNodes, type ExecutionNode } from '../api/nodes'
import { listRooms } from '../api/rooms'
import { runtimeDisplayName } from '../api/meta'
import { createSecretary as apiCreateSecretary } from '../api/secretary'
import { patchSettings } from '../api/settings'
import { DEFAULT_SECRETARY_SKILL_ID, DEFAULT_SECRETARY_SKILL_NAME } from '../lib/settingsView'
import type { CreateAgentInput, CreateSecretaryInput, PersonaTemplate, RuntimeInfo } from '../api/types'
import { pickDefaultLeaderTemplate } from '../lib/personaTemplates'
import { useAgentsStore } from '../stores/agents'
import { useMetaStore } from '../stores/meta'
import { usePersonaTemplatesStore } from '../stores/personaTemplates'
import { useProjectsStore } from '../stores/projects'
import { useSecretaryStore } from '../stores/secretary'
import { useSkillsStore } from '../stores/skills'
import { useUiStore } from '../stores/ui'
import PersonaTemplatePicker from './persona/PersonaTemplatePicker.vue'
import Avatar from './ui/Avatar.vue'
import Button from './ui/Button.vue'
import Icon from './ui/Icon.vue'
import SelectInput from './ui/SelectInput.vue'
import Textarea from './ui/Textarea.vue'
import TextInput from './ui/TextInput.vue'

/**
 * 8-step first-run onboarding (Stage 1 `onboarding.md` v3.0 / CR-003):
 *
 *   01–04  intro (welcome / roles / rooms / attention)
 *   05     execution node (GET /nodes; local node auto-joins; skippable)
 *   06     Secretary (REQUIRED; POST /secretary then POST /agents/{id}/start;
 *          failures stay on the step and can be retried; no skip)
 *   07     first leader (optional; POST /agents with an online nodeId; start)
 *   08     first project (optional; POST /projects) → finish
 *
 * Finishing writes `{onboarding:{completed:true}}` (the hub refuses without a
 * secretary → 409 SECRETARY_REQUIRED), reloads `/meta`, then lands on the boss
 * room (`/secretary`).
 */
const router = useRouter()
const meta = useMetaStore()
const secretary = useSecretaryStore()
const agents = useAgentsStore()
const projects = useProjectsStore()
const skills = useSkillsStore()
const ui = useUiStore()

const TOTAL_STEPS = 8
const DEFAULT_SECRETARY_NAME = 'Old Humpy'
const DEFAULT_PROJECT_NAME = '我的第一个项目'

interface IntroSlide {
  title: string
  body: string
  visual: 'welcome' | 'roles' | 'rooms' | 'attention'
}

const introSlides: IntroSlide[] = [
  {
    title: '把一支 AI 团队<br />放在一张桌子上',
    body: 'Agent Groups 是一个开源自托管的单机平台。你给目标和判断，AI leader 接住细节、组织 niuma 交付。',
    visual: 'welcome',
  },
  {
    title: '秘书帮你用 Hub、传话与整理文书',
    body: '你把指示交给秘书；秘书帮你使用 Hub、按你的指示传话、整理文书与会议纪要，不替你做决定。leader 负责交付，niuma 的细节在 leader 那里。',
    visual: 'roles',
  },
  {
    title: '一切都在房间里',
    body: 'Leader 房间、会议、验收都是聊天室；会议已独立为全局会议空间，可多 leader 同会。每个角色都有 site：当前所在 room。',
    visual: 'rooms',
  },
  {
    title: '只处理需要你的事',
    body: '有 leader 需要你时，Leader 页会标出来；审批和知会是消息，不再单独占待办。',
    visual: 'attention',
  },
]

/* -------------------------------------------------------------------------- */
/* Step / progress / error                                                     */
/* -------------------------------------------------------------------------- */

interface SavedProgress {
  step: number
  skippedLeader: boolean
  leaderCreated: { id: string; name: string; slug: string } | null
  leaderStarted: boolean
  projectCreated: { id: string; name: string } | null
}

const PROGRESS_KEY = 'ag.onboarding.progress'

/** Reload-safe local progress: refresh resumes the same step, never re-creates data. */
function readProgress(): Partial<SavedProgress> | null {
  try {
    const raw = sessionStorage.getItem(PROGRESS_KEY)
    if (!raw) return null
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return null
    return parsed as Partial<SavedProgress>
  } catch {
    return null
  }
}

function clearProgress(): void {
  try {
    sessionStorage.removeItem(PROGRESS_KEY)
  } catch {
    // sessionStorage unavailable (private mode): progress simply is not persisted.
  }
}

const savedProgress = readProgress()
const savedStep =
  typeof savedProgress?.step === 'number' && savedProgress.step >= 1 && savedProgress.step <= TOTAL_STEPS
    ? Math.floor(savedProgress.step)
    : 1
const savedLeader: SavedProgress['leaderCreated'] =
  savedProgress?.leaderCreated && typeof savedProgress.leaderCreated === 'object'
    ? savedProgress.leaderCreated
    : null
const savedProject: SavedProgress['projectCreated'] =
  savedProgress?.projectCreated && typeof savedProgress.projectCreated === 'object'
    ? savedProgress.projectCreated
    : null

const step = ref(savedStep)
const setupError = ref('')
const nodeError = ref('')
const titleEl = ref<HTMLElement | null>(null)

const intro = computed(() => step.value <= 4)
const introSlide = computed<IntroSlide>(() => introSlides[Math.min(step.value, 4) - 1] ?? introSlides[0])
const stepLabel = computed(() => `${String(step.value).padStart(2, '0')} / ${String(TOTAL_STEPS).padStart(2, '0')}`)
const progress = computed(() => (step.value / TOTAL_STEPS) * 100)
const visualKey = computed(() => {
  if (intro.value) return introSlide.value.visual
  if (step.value === 5) return 'node'
  if (step.value === 6) return 'secretary'
  if (step.value === 7) return 'leader'
  return 'project'
})
const currentError = computed(() => setupError.value || (step.value === 5 ? nodeError.value : ''))

function goTo(next: number): void {
  if (next < 1 || next > TOTAL_STEPS || next === step.value) return
  setupError.value = ''
  step.value = next
}

function goPrev(): void {
  if (step.value <= 1 || busy.value) return
  goTo(step.value - 1)
}

function skipIntro(): void {
  goTo(5)
}

/* -------------------------------------------------------------------------- */
/* Execution nodes (GET /nodes)                                                */
/* -------------------------------------------------------------------------- */

const nodes = ref<ExecutionNode[]>([])
const nodeId = ref('')
let nodePollTimer: number | undefined

const selectedNode = computed<ExecutionNode | null>(() => nodes.value.find((node) => node.id === nodeId.value) ?? null)
const nodeUsable = computed(() => selectedNode.value?.status === 'online')
const nodeOnlineCount = computed(() => nodes.value.filter((node) => node.status === 'online').length)

function nodeStatusLabel(status: ExecutionNode['status']): string {
  switch (status) {
    case 'online':
      return '在线'
    case 'recently_lost':
      return '最近失联'
    case 'revoked':
      return '已撤销'
    default:
      return '离线'
  }
}

async function loadNodes(): Promise<void> {
  try {
    const next = await listNodes()
    nodes.value = next
    nodeError.value = ''
    const current = next.find((node) => node.id === nodeId.value)
    if (current?.status === 'online') return
    const online = next.find((node) => node.status === 'online')
    if (online) {
      nodeId.value = online.id
      return
    }
    if (!current) nodeId.value = next[0]?.id ?? ''
  } catch (cause) {
    nodeError.value = `读取执行节点失败：${errorMessage(cause)}`
  }
}

function stopNodePoll(): void {
  if (nodePollTimer !== undefined) {
    window.clearInterval(nodePollTimer)
    nodePollTimer = undefined
  }
}

function startNodePoll(): void {
  stopNodePoll()
  nodePollTimer = window.setInterval(() => {
    void loadNodes().then(() => {
      if (nodeUsable.value) stopNodePoll()
    })
  }, 2000)
}

async function enterNodeStep(): Promise<void> {
  await loadNodes()
  if (step.value !== 5) return
  if (!nodeUsable.value) startNodePoll()
}

function continueNode(): void {
  if (!nodeUsable.value) return
  stopNodePoll()
  goTo(6)
}

function skipNode(): void {
  if (busy.value) return
  stopNodePoll()
  goTo(6)
}

/* -------------------------------------------------------------------------- */
/* Runtimes (/meta.runtimes)                                                   */
/* -------------------------------------------------------------------------- */

const runtimes = computed<RuntimeInfo[]>(() => meta.runtimes)
const readyRuntimes = computed(() => runtimes.value.filter((runtime) => runtime.state === 'ready'))
const rechecking = ref(false)

function runtimeStateLabel(runtime: RuntimeInfo): string {
  switch (runtime.state) {
    case 'ready':
      return '可用'
    case 'missing':
      return '未安装'
    case 'unsupported':
      return '版本不支持'
    case 'error':
      return '检测异常'
    default:
      return '状态未知'
  }
}

function runtimeOptionLabel(runtime: RuntimeInfo): string {
  return runtime.state === 'ready' ? `${runtime.name} · 可用` : `${runtime.name} · ${runtimeStateLabel(runtime)}`
}

function runtimeNameOf(id: string): string {
  return runtimes.value.find((runtime) => runtime.id === id)?.name || (id ? runtimeDisplayName(id) : '')
}

function runtimeDefaults(runtimeId: string): { model: string; provider: string } {
  if (runtimeId === 'dsh') {
    const defaults = meta.meta?.dshDefaults
    return { model: defaults?.model ?? '', provider: defaults?.provider ?? '' }
  }
  if (runtimeId === 'opencode') {
    // OpenCode's zero-config default is a FREE model; show it so the choice is
    // explicit and an operator can swap it (or clear the model to fall back).
    return { model: 'deepseek-v4.1-flash-free', provider: 'opencode' }
  }
  return { model: '', provider: '' }
}

const dshDefaultsHint = computed(() => {
  const defaults = meta.meta?.dshDefaults
  if (!defaults || (!defaults.model && !defaults.provider)) return ''
  const pair = [defaults.provider, defaults.model].filter(Boolean).join(' / ')
  return `默认继承本机 DSH 配置：${pair}${defaults.credentialsAvailable === false ? '（未检测到本机凭据）' : ''}，可修改。`
})

async function recheckRuntimes(): Promise<void> {
  if (rechecking.value) return
  rechecking.value = true
  try {
    await Promise.all([meta.load(true), loadNodes()])
    if (meta.error) ui.toast(`runtime 检测失败：${meta.error}`, 'error')
    else ui.toast('已重新检测 runtime', 'info')
  } finally {
    rechecking.value = false
  }
}

/* -------------------------------------------------------------------------- */
/* 06 · Secretary (required)                                                   */
/* -------------------------------------------------------------------------- */

const secretaryName = ref(DEFAULT_SECRETARY_NAME)
const secretaryRuntime = ref('')
const secretaryModel = ref('')
const secretaryProvider = ref('')
const secretaryPrompt = ref('')
const secretaryPromptTouched = ref(false)
/** Default Secretary persona from GET /meta.promptDefaults (M9); no local copy. */
const defaultSecretaryPersona = computed(
  () => meta.meta?.promptDefaults?.defaultSecretaryPersona?.trim() || '',
)
const secretarySkills = ref<string[]>([DEFAULT_SECRETARY_SKILL_ID])
const secretaryModelTouched = ref(false)
const secretaryProviderTouched = ref(false)
const secretaryNameSuggesting = ref(false)
const secretaryBusy = ref(false)
const secretaryCreated = ref(false)
const secretaryRunning = ref(false)
const leaderRoomCount = ref(0)

const secretaryAvailable = computed(() => readyRuntimes.value.length > 0)
const secretaryIsDsh = computed(() => secretaryRuntime.value === 'dsh')
const secretaryIsOpencode = computed(() => secretaryRuntime.value === 'opencode')
const secretaryDshIncomplete = computed(
  () => secretaryIsDsh.value && (!secretaryModel.value.trim() || !secretaryProvider.value.trim()),
)
const skillOptions = computed(() => skills.selectable())

const secretarySummary = computed(() => {
  const info = secretary.info
  const skillList = info?.skills?.length ? info.skills : secretarySkills.value
  return {
    name: info?.agent.name || secretaryName.value.trim() || DEFAULT_SECRETARY_NAME,
    runtime: info?.agent.runtime || runtimeNameOf(secretaryRuntime.value) || '—',
    model: info?.agent.model || secretaryModel.value.trim() || 'runtime 默认',
    prompt: info?.prompt || secretaryPrompt.value.trim() || defaultSecretaryPersona.value || '（使用平台默认人格）',
    skills: skillList,
  }
})

const secretaryPrimaryLabel = computed(() => {
  if (secretaryBusy.value) return secretaryCreated.value ? '启动中…' : '创建中…'
  if (secretaryCreated.value) return secretaryRunning.value ? '继续' : '重试启动'
  return '创建秘书并继续'
})

const secretaryPrimaryDisabled = computed(() => {
  if (secretaryBusy.value) return true
  if (secretaryCreated.value) return false
  return !secretaryAvailable.value || secretaryDshIncomplete.value
})

function errorCode(cause: unknown): string {
  return cause instanceof ApiError ? cause.code : ''
}

function detailSuffix(cause: unknown): string {
  const text = errorMessage(cause).trim()
  return text ? `（${text}）` : ''
}

function secretaryErrorSuffix(cause: unknown): string {
  const code = errorCode(cause)
  if (code === 'SECRETARY_REQUIRED' || code === 'SECRETARY_NOT_CREATED') return '（尚未创建秘书）'
  return detailSuffix(cause)
}

function buildSecretaryInput(): CreateSecretaryInput {
  return {
    name: secretaryName.value.trim() || DEFAULT_SECRETARY_NAME,
    runtime: secretaryRuntime.value,
    model: secretaryModel.value.trim() || undefined,
    provider: secretaryProvider.value.trim() || undefined,
    prompt: secretaryPrompt.value.trim() || undefined,
    skills: secretarySkills.value.length ? [...secretarySkills.value] : undefined,
  }
}

function toggleSecretarySkill(id: string): void {
  const index = secretarySkills.value.indexOf(id)
  if (index >= 0) secretarySkills.value.splice(index, 1)
  else secretarySkills.value.push(id)
}

async function regenerateSecretaryName(): Promise<void> {
  if (secretaryNameSuggesting.value || secretaryBusy.value || secretaryCreated.value) return
  secretaryNameSuggesting.value = true
  try {
    const next = await suggestAgentName()
    if (next.name) secretaryName.value = next.name
  } catch (cause) {
    ui.toast(`名称建议暂不可用：${errorMessage(cause)}`, 'error')
  } finally {
    secretaryNameSuggesting.value = false
  }
}

async function refreshLeaderRoomCount(): Promise<void> {
  const id = secretary.id
  if (!id) return
  try {
    const rooms = await listRooms()
    leaderRoomCount.value = rooms.filter((room) => room.kind === 'leader' && room.members.includes(id)).length
  } catch {
    leaderRoomCount.value = 0
  }
}

async function loadExistingSecretary(): Promise<void> {
  try {
    const info = await secretary.load(true)
    if (!info) return
    secretaryCreated.value = true
    secretaryRunning.value = true
    secretaryName.value = info.agent.name || DEFAULT_SECRETARY_NAME
    const effective = info.effectiveConfig
    const rawRuntime =
      (effective?.runtime as string | undefined) ||
      (typeof info.config.runtime === 'string' ? info.config.runtime : '') ||
      ''
    if (rawRuntime) secretaryRuntime.value = rawRuntime
    secretaryModel.value = info.agent.model || effective?.model || ''
    secretaryProvider.value = info.agent.provider || effective?.provider || ''
    secretaryPrompt.value = info.prompt || ''
    if (info.skills?.length) secretarySkills.value = [...info.skills]
    void refreshLeaderRoomCount()
  } catch {
    // A failed lookup is not a creation: the form still calls POST and reports errors inline.
  }
}

async function startSecretary(): Promise<void> {
  const result = await secretary.start()
  if (result.error) {
    secretaryRunning.value = false
    setupError.value = `启动秘书失败，请重试。${result.error ? `（${result.error}）` : ''}`
    return
  }
  secretaryRunning.value = true
  setupError.value = ''
  void refreshLeaderRoomCount()
}

async function handleSecretaryPrimary(): Promise<void> {
  if (secretaryBusy.value) return
  if (secretaryCreated.value) {
    if (secretaryRunning.value) {
      goTo(7)
      return
    }
    secretaryBusy.value = true
    try {
      await startSecretary()
    } finally {
      secretaryBusy.value = false
    }
    return
  }
  if (!secretaryAvailable.value || secretaryDshIncomplete.value) return
  setupError.value = ''
  secretaryBusy.value = true
  try {
    let created = false
    try {
      await apiCreateSecretary(buildSecretaryInput())
      created = true
    } catch (cause) {
      if (errorCode(cause) !== 'SECRETARY_EXISTS') {
        setupError.value = `创建秘书失败，请重试。${secretaryErrorSuffix(cause)}`
        return
      }
      // Already created (e.g. an earlier attempt failed at start): adopt and start it.
    }
    await secretary.load(true)
    if (!secretary.info) {
      setupError.value = created
        ? '创建秘书失败，请重试。'
        : '创建秘书失败，请重试。（未能读取已存在的秘书）'
      return
    }
    secretaryCreated.value = true
    void refreshLeaderRoomCount()
    await startSecretary()
  } finally {
    secretaryBusy.value = false
  }
}

/* -------------------------------------------------------------------------- */
/* 07 · First leader (optional)                                                */
/* -------------------------------------------------------------------------- */

const leaderNodeId = ref('')
const leaderRuntime = ref('')
const leaderModel = ref('')
const leaderProvider = ref('')
const leaderModelTouched = ref(false)
const leaderProviderTouched = ref(false)
const leaderName = ref('')
const leaderSlug = ref('')
const leaderPrompt = ref('')
const leaderPromptTouched = ref(false)
const leaderPersonaTemplateId = ref('')
const templateStore = usePersonaTemplatesStore()
let leaderTemplateInit: Promise<void> | null = null
const leaderNameSuggesting = ref(false)
const leaderCreating = ref(false)
const leaderCreated = ref<{ id: string; name: string; slug: string } | null>(savedLeader)
const leaderStarted = ref(savedProgress?.leaderStarted === true && Boolean(savedLeader))
const skippedLeader = ref(savedProgress?.skippedLeader === true)

const leaderNode = computed<ExecutionNode | null>(() => nodes.value.find((node) => node.id === leaderNodeId.value) ?? null)
const leaderNodeUsable = computed(() => leaderNode.value?.status === 'online')
const leaderIsDsh = computed(() => leaderRuntime.value === 'dsh')
const leaderIsOpencode = computed(() => leaderRuntime.value === 'opencode')
const leaderDshIncomplete = computed(
  () => leaderIsDsh.value && (!leaderModel.value.trim() || !leaderProvider.value.trim()),
)
const leaderAvailable = computed(
  () => leaderNodeUsable.value && readyRuntimes.value.length > 0 && !leaderDshIncomplete.value,
)
const leaderPreviewName = computed(() => {
  if (leaderCreated.value) return leaderCreated.value.name
  if (skippedLeader.value) return '不创建 leader'
  return leaderName.value.trim() || 'Brave Alice'
})
const leaderPreviewSlug = computed(() => {
  if (leaderCreated.value) return leaderCreated.value.id
  if (skippedLeader.value) return '可稍后在 Leader 页创建'
  return leaderSlug.value || 'brave-alice'
})
const leaderPlateStatus = computed(() => {
  if (leaderCreated.value) return '已创建'
  return skippedLeader.value ? '已跳过' : '预览'
})
const leaderPrimaryLabel = computed(() => {
  if (leaderCreating.value) return leaderCreated.value ? '启动中…' : '创建中…'
  if (leaderCreated.value) return leaderStarted.value ? '继续' : '重试启动'
  return '创建并继续'
})
const leaderPrimaryDisabled = computed(() => {
  if (leaderCreating.value) return true
  if (leaderCreated.value) return false
  return !leaderAvailable.value
})

function pickLeaderNode(): void {
  const current = nodes.value.find((node) => node.id === leaderNodeId.value)
  if (current?.status === 'online') return
  const preferred =
    nodes.value.find((node) => node.id === nodeId.value && node.status === 'online') ??
    nodes.value.find((node) => node.status === 'online')
  leaderNodeId.value = preferred?.id ?? current?.id ?? nodes.value[0]?.id ?? ''
}

async function refreshLeaderName(force = true): Promise<void> {
  if (leaderNameSuggesting.value) return
  leaderNameSuggesting.value = true
  try {
    const next = await suggestAgentName()
    if (next.slug) leaderSlug.value = next.slug
    if (next.name && (force || !leaderName.value.trim())) leaderName.value = next.name
  } catch (cause) {
    if (force) ui.toast(`名称建议暂不可用：${errorMessage(cause)}`, 'error')
  } finally {
    leaderNameSuggesting.value = false
  }
}

/** Select the default leader template and prefill the editable persona body. */
async function ensureLeaderTemplate(): Promise<void> {
  if (leaderPersonaTemplateId.value || leaderCreated.value) return
  if (!leaderTemplateInit) {
    leaderTemplateInit = (async () => {
      await Promise.allSettled([meta.load(), templateStore.load()])
      if (leaderPersonaTemplateId.value || leaderCreated.value) return
      const template = pickDefaultLeaderTemplate(
        templateStore.templates,
        meta.meta?.promptDefaults?.defaultLeaderTemplateId,
      )
      if (!template) return
      leaderPersonaTemplateId.value = template.id
      if (!leaderPromptTouched.value && !leaderPrompt.value.trim()) leaderPrompt.value = template.body
    })().finally(() => {
      leaderTemplateInit = null
    })
  }
  await leaderTemplateInit
}

function applyLeaderTemplate(template: PersonaTemplate): void {
  leaderPrompt.value = template.body
  leaderPromptTouched.value = true
}

async function prepareLeaderStep(): Promise<void> {
  await loadNodes()
  pickLeaderNode()
  if (!leaderName.value.trim() && !leaderSlug.value) await refreshLeaderName(false)
  await ensureLeaderTemplate()
}

async function startCreatedLeader(): Promise<void> {
  const created = leaderCreated.value
  if (!created) return
  const ownBusy = !leaderCreating.value
  if (ownBusy) leaderCreating.value = true
  try {
    await agents.start(created.id)
    leaderStarted.value = true
    setupError.value = ''
    goTo(8)
  } catch (cause) {
    leaderStarted.value = false
    setupError.value = `leader 已创建，但启动失败：${errorMessage(cause)}。可重试启动或跳过此步。`
  } finally {
    if (ownBusy) leaderCreating.value = false
  }
}

async function handleLeaderPrimary(): Promise<void> {
  if (leaderCreating.value) return
  if (leaderCreated.value) {
    if (leaderStarted.value) {
      goTo(8)
      return
    }
    await startCreatedLeader()
    return
  }
  if (!leaderAvailable.value) return
  setupError.value = ''
  leaderCreating.value = true
  try {
    const input: CreateAgentInput = {
      role: 'leader',
      runtime: leaderRuntime.value,
      prompt: leaderPrompt.value.trim() || undefined,
      personaTemplateId: leaderPersonaTemplateId.value || undefined,
    }
    if (leaderName.value.trim()) input.name = leaderName.value.trim()
    if (leaderSlug.value) input.slug = leaderSlug.value
    if (leaderNodeId.value) input.nodeId = leaderNodeId.value
    if (leaderModel.value.trim()) input.model = leaderModel.value.trim()
    if (leaderProvider.value.trim()) input.provider = leaderProvider.value.trim()
    let created: { id: string; name: string }
    try {
      const agent = await agents.createLeader(input)
      created = { id: agent.id, name: agent.name || leaderName.value.trim() || 'Leader' }
    } catch (cause) {
      setupError.value = `创建 leader 失败，请重试。${detailSuffix(cause)}`
      return
    }
    leaderCreated.value = { id: created.id, name: created.name, slug: leaderSlug.value }
    skippedLeader.value = false
    await startCreatedLeader()
  } finally {
    leaderCreating.value = false
  }
}

function skipLeader(): void {
  if (leaderCreating.value) return
  skippedLeader.value = true
  goTo(8)
}

/* -------------------------------------------------------------------------- */
/* 08 · First project (optional) → finish                                      */
/* -------------------------------------------------------------------------- */

const projectName = ref(DEFAULT_PROJECT_NAME)
const autoGit = ref(true)
const projectCreating = ref(false)
const projectCreated = ref<{ id: string; name: string } | null>(savedProject)
const finishing = ref(false)

const projectButtonLabel = computed(() => {
  if (projectCreating.value) return '创建中…'
  if (finishing.value) return '保存中…'
  return '进入 Agent Groups'
})

const projectPlateStatus = computed(() => (projectCreated.value ? '已创建' : '预览'))

async function handleProjectPrimary(): Promise<void> {
  if (projectCreating.value || finishing.value) return
  setupError.value = ''
  if (projectCreated.value) {
    await finishOnboarding()
    return
  }
  projectCreating.value = true
  try {
    const name = projectName.value.trim() || DEFAULT_PROJECT_NAME
    let project: { id: string; name: string }
    try {
      const created = await projects.create({ name })
      project = { id: created.id, name: created.name || name }
    } catch (cause) {
      setupError.value = `创建项目失败，请重试。${detailSuffix(cause)}`
      return
    }
    projectCreated.value = project
    if (leaderCreated.value?.id) {
      try {
        await patchAgentConfig(leaderCreated.value.id, { defaultProjectId: project.id })
      } catch (cause) {
        ui.toast(`项目已创建，但回填 leader 默认项目失败：${errorMessage(cause)}`, 'error')
      }
    }
    await finishOnboarding()
  } finally {
    projectCreating.value = false
  }
}

async function skipProject(): Promise<void> {
  if (projectCreating.value || finishing.value) return
  setupError.value = ''
  await finishOnboarding()
}

async function finishOnboarding(): Promise<void> {
  if (finishing.value) return
  finishing.value = true
  setupError.value = ''
  try {
    try {
      await patchSettings({ autogit: { enabled: autoGit.value }, onboarding: { completed: true } })
    } catch (cause) {
      const code = errorCode(cause)
      if (code === 'SECRETARY_REQUIRED' || code === 'SECRETARY_NOT_CREATED') {
        goTo(6)
        setupError.value = '完成引导前必须先创建秘书，请回到第 06 步创建秘书。'
        return
      }
      setupError.value = `保存引导完成状态失败：${errorMessage(cause)}`
      return
    }
    await meta.load(true)
    if (meta.meta?.onboardingCompleted !== true) {
      setupError.value = meta.error ? `无法确认引导完成状态：${meta.error}` : '引导完成状态尚未生效，请重试。'
      return
    }
    clearProgress()
    ui.toast('引导已完成，欢迎使用 Agent Groups')
    // The App route gate redirects /setup → /leaders as soon as onboardingCompleted
    // flips; let that navigation start, then land explicitly on the boss room.
    await nextTick()
    await router.replace('/secretary').catch(() => undefined)
    await nextTick()
    if (router.currentRoute.value.name !== 'secretary') {
      await router.replace('/secretary').catch(() => undefined)
    }
  } finally {
    finishing.value = false
  }
}

/* -------------------------------------------------------------------------- */
/* Derived busy state + watchers                                               */
/* -------------------------------------------------------------------------- */

const busy = computed(
  () => secretaryBusy.value || leaderCreating.value || projectCreating.value || finishing.value,
)

watch(step, (value) => {
  if (value !== 5) stopNodePoll()
  if (value === 5) void enterNodeStep()
  if (value === 7) void prepareLeaderStep()
  void nextTick(() => titleEl.value?.focus({ preventScroll: true }))
})

// Secretary runtime defaults (inherited DSH model/provider when the runtime is DSH).
watch(secretaryRuntime, (next) => {
  if (secretaryCreated.value) return
  secretaryModelTouched.value = false
  secretaryProviderTouched.value = false
  const defaults = runtimeDefaults(next)
  secretaryModel.value = defaults.model
  secretaryProvider.value = defaults.provider
})

watch(
  readyRuntimes,
  (list) => {
    if (secretaryCreated.value) return
    if (list.some((runtime) => runtime.id === secretaryRuntime.value)) return
    secretaryRuntime.value = list[0]?.id ?? ''
  },
  { immediate: true },
)

// Leader runtime defaults.
watch(leaderRuntime, (next) => {
  if (leaderCreated.value) return
  leaderModelTouched.value = false
  leaderProviderTouched.value = false
  const defaults = runtimeDefaults(next)
  leaderModel.value = defaults.model
  leaderProvider.value = defaults.provider
})

watch(
  readyRuntimes,
  (list) => {
    if (leaderCreated.value) return
    if (list.some((runtime) => runtime.id === leaderRuntime.value)) return
    leaderRuntime.value = list[0]?.id ?? ''
  },
  { immediate: true },
)

watch(
  () => meta.meta?.promptDefaults?.defaultSecretaryPersona,
  (value) => {
    if (secretaryCreated.value || secretaryPromptTouched.value) return
    secretaryPrompt.value = value?.trim() || ''
  },
  { immediate: true },
)

watch(
  () => meta.meta?.dshDefaults,
  () => {
    const defaults = runtimeDefaults('dsh')
    if (!secretaryCreated.value && secretaryRuntime.value === 'dsh') {
      if (!secretaryModelTouched.value && !secretaryModel.value) secretaryModel.value = defaults.model
      if (!secretaryProviderTouched.value && !secretaryProvider.value) secretaryProvider.value = defaults.provider
    }
    if (!leaderCreated.value && leaderRuntime.value === 'dsh') {
      if (!leaderModelTouched.value && !leaderModel.value) leaderModel.value = defaults.model
      if (!leaderProviderTouched.value && !leaderProvider.value) leaderProvider.value = defaults.provider
    }
  },
)

watch(
  nodes,
  () => {
    if (leaderCreated.value) return
    pickLeaderNode()
  },
  { immediate: true },
)

// The node picked in step 05 is the default placement for the first leader.
watch(nodeId, (id) => {
  if (leaderCreated.value) return
  if (nodes.value.find((node) => node.id === id)?.status === 'online') leaderNodeId.value = id
})

watch(
  [step, skippedLeader, leaderCreated, leaderStarted, projectCreated],
  () => {
    try {
      sessionStorage.setItem(
        PROGRESS_KEY,
        JSON.stringify({
          step: step.value,
          skippedLeader: skippedLeader.value,
          leaderCreated: leaderCreated.value,
          leaderStarted: leaderStarted.value,
          projectCreated: projectCreated.value,
        }),
      )
    } catch {
      // sessionStorage unavailable: onboarding still works without resume-on-refresh.
    }
  },
  { deep: true },
)

onMounted(() => {
  void loadNodes()
  void skills.load()
  void loadExistingSecretary()
  void meta.load(true)
  if (step.value === 5) void enterNodeStep()
  if (step.value === 7) void prepareLeaderStep()
  void nextTick(() => titleEl.value?.focus({ preventScroll: true }))
})

onBeforeUnmount(() => {
  stopNodePoll()
})
</script>

<template>
  <div class="onboard" data-testid="setup-page" :data-step="step">
    <header class="ob-top">
      <div class="brand">
        <span class="brand-mark" aria-hidden="true">
          <svg width="20" height="20" viewBox="0 0 28 28" fill="none">
            <path d="M7.5 5.5h-3v17h3M20.5 5.5h3v17h-3" stroke="currentColor" stroke-width="1.4" />
            <circle cx="10.8" cy="14" r="1.25" fill="currentColor" />
            <circle cx="14" cy="14" r="1.6" fill="currentColor" />
            <circle cx="17.2" cy="14" r="1.25" fill="currentColor" />
          </svg>
        </span>
        <span class="brand-name">Agent Groups</span>
      </div>
      <span class="ob-step" data-testid="setup-step-label">{{ stepLabel }}</span>
      <span class="topbar-spacer"></span>
      <button
        v-if="step <= 4"
        class="btn btn-quiet btn-sm ob-skip"
        type="button"
        data-testid="setup-skip-intro"
        @click="skipIntro"
      >
        跳过介绍
      </button>
    </header>
    <div
      class="ob-progress"
      role="progressbar"
      aria-label="引导进度"
      :aria-valuenow="step"
      aria-valuemin="1"
      :aria-valuemax="TOTAL_STEPS"
    >
      <span :style="{ width: progress + '%' }"></span>
    </div>

    <div class="ob-scroll">
      <div class="ob-wrap">
        <div v-if="currentError" class="setup-error-bar" data-testid="setup-error" role="alert">
          {{ currentError }}
        </div>
        <section class="ob-shell" :class="{ 'has-setup': step >= 5 }">
          <main class="ob-main">
            <h1 v-if="intro" ref="titleEl" tabindex="-1" class="ob-title" v-html="introSlide.title"></h1>
            <h1 v-else-if="step === 5" ref="titleEl" tabindex="-1" class="ob-title compact">把当前设备<br />接入为执行节点</h1>
            <h1 v-else-if="step === 6" ref="titleEl" tabindex="-1" class="ob-title compact">创建你的秘书</h1>
            <h1 v-else-if="step === 7" ref="titleEl" tabindex="-1" class="ob-title compact">选择执行节点，<br />创建第一个 leader</h1>
            <h1 v-else ref="titleEl" tabindex="-1" class="ob-title compact">创建第一个项目</h1>
            <p v-if="intro" class="ob-body">{{ introSlide.body }}</p>
            <p v-else-if="step === 5" class="ob-body">
              leader / niuma 运行在执行节点上，使用那台机器的 CLI、凭据和工作区。
            </p>
            <p v-else-if="step === 7" class="ob-body">
              runtime 需你自行安装并登录；leader 启动后节点锁定，不能切换。
            </p>
          </main>

          <aside class="ob-visual" :data-visual="visualKey" aria-live="polite">
            <div v-if="step === 1" class="ob-plate ob-welcome">
              <div class="ob-plate-top"><span>欢迎 / 01</span><span>V2.0</span></div>
              <div class="ob-welcome-lede">
                <span class="ob-welcome-kicker">自托管 · 单机</span>
                <b>早上好。</b>
                <span>你给目标，leader 接住人，niuma 干活。</span>
              </div>
              <div class="ob-stat-row">
                <div><b>1</b><span>boss</span></div>
                <div><b>4</b><span>leader</span></div>
                <div><b>8</b><span>niuma</span></div>
                <div><b>3</b><span>房间</span></div>
              </div>
              <div class="ob-welcome-list">
                <span>Leader 房间 · 会议 · 验收</span>
                <span>数据留在本地</span>
              </div>
            </div>

            <div v-else-if="step === 2" class="ob-plate ob-roles">
              <div class="ob-plate-top"><span>角色 / 02</span><span>1 → 1 → N</span></div>
              <div class="ob-chain">
                <div class="ob-chain-node">
                  <span class="avatar">你</span>
                  <div><b>你 · boss</b><span>给目标、判断和验收结论</span></div>
                  <span class="tag">1</span>
                </div>
                <div class="ob-chain-link"><span></span><em>目标 / 判断</em></div>
                <div class="ob-chain-node">
                  <span class="avatar">L</span>
                  <div><b>leader</b><span>接住细节，先自验</span></div>
                  <span class="tag">汇报结论</span>
                </div>
                <div class="ob-chain-link"><span></span><em>拆任务 / 验收</em></div>
                <div class="ob-chain-node">
                  <span class="avatar">N</span>
                  <div><b>niuma</b><span>执行 / 交付 / 回报</span></div>
                  <span class="tag">团队</span>
                </div>
              </div>
              <div class="ob-note">niuma 不直接找你；leader 先挡住细节。</div>
            </div>

            <div v-else-if="step === 3" class="ob-plate ob-rooms">
              <div class="ob-plate-top"><span>房间 / 03</span><span>Leader 房间 · 会议 · 验收</span></div>
              <div class="ob-mini-tabs"><span>Leader 房间</span><span class="on">会议</span><span>验收</span></div>
              <div class="ob-mini-bubble"><b>Brave Alice</b><span>需要你定：这一轮是否包含跨零点对账？</span></div>
              <div class="ob-mini-bubble me">先不包含，跨零点放下一轮。</div>
              <div class="ob-mini-record"><b>上下文卡</b><span>需求已更新 · 范围 / 验收 / 下一步</span></div>
            </div>

            <div v-else-if="step === 4" class="ob-plate ob-attention">
              <div class="ob-plate-top"><span>需要你的事 / 04</span><span>2 待处理</span></div>
              <div class="ob-attention-row"><span class="avatar">B</span><div><b>Brave Alice</b><span>需要你定：这一轮是否包含跨零点对账</span></div><span class="tag alert">会议</span></div>
              <div class="ob-attention-row"><span class="avatar">C</span><div><b>Calm Oscar</b><span>申请一次越界操作</span></div><span class="tag alert">审批</span></div>
              <div class="ob-attention-row"><span class="avatar">S</span><div><b>Sunny Leo</b><span>办公室已交付第一版</span></div><span class="tag">知会</span></div>
              <div class="ob-attention-foot"><span class="dot"></span><span>审批 / 知会是消息；只有会议 / 验收占待办。</span></div>
            </div>

            <div v-else-if="step === 5" class="ob-plate ob-preview">
              <div class="ob-plate-top"><span>node / 05</span><span>{{ nodeUsable ? '已接入' : '等待接入' }}</span></div>
              <div class="ob-preview-agent">
                <span class="avatar">{{ selectedNode?.name.charAt(0) || 'N' }}</span>
                <div>
                  <b>{{ selectedNode?.name || '当前设备' }}</b>
                  <span class="mono">{{ selectedNode ? `${selectedNode.platform || '—'} · ${selectedNode.arch || '—'}` : '执行节点' }}</span>
                </div>
              </div>
              <div class="ob-preview-meta">
                <span>状态</span>
                <b>{{ selectedNode ? nodeStatusLabel(selectedNode.status) : '未接入' }}</b>
              </div>
              <div class="ob-preview-meta">
                <span>runtime</span>
                <b>{{ selectedNode?.runtimes.length || 0 }} 个可用</b>
              </div>
            </div>

            <div v-else-if="step === 6" class="ob-plate ob-preview ob-secretary-plate">
              <div class="ob-plate-top"><span>secretary / 06</span><span>{{ secretaryCreated ? '已创建' : '待创建' }}</span></div>
              <div class="ob-preview-agent">
                <Avatar :name="secretaryName || DEFAULT_SECRETARY_NAME" seed="secretary" />
                <div>
                  <b>{{ secretaryName || DEFAULT_SECRETARY_NAME }}</b>
                  <span class="mono">Secretary</span>
                </div>
              </div>
              <div class="ob-preview-meta">
                <span>runtime</span>
                <b>{{ runtimeNameOf(secretaryRuntime) || '未选择' }}</b>
              </div>
              <div class="ob-preview-meta">
                <span>model</span>
                <b>{{ secretaryModel || 'runtime 默认' }}</b>
              </div>
              <div class="ob-preview-meta">
                <span>site</span>
                <b>boss room</b>
              </div>
              <div class="ob-preview-meta">
                <span>skills</span>
                <b>{{ secretarySkills.length ? secretarySkills.join(' · ') : '—' }}</b>
              </div>
              <div class="ob-preview-prompt">
                <span>prompt</span>
                <p>{{ secretaryPrompt || '（使用平台默认）' }}</p>
              </div>
            </div>

            <div v-else-if="step === 7" class="ob-plate ob-preview">
              <div class="ob-plate-top"><span>leader / 07</span><span>{{ leaderPlateStatus }}</span></div>
              <div class="ob-preview-agent">
                <span class="avatar">{{ leaderPreviewName.charAt(0) || 'L' }}</span>
                <div>
                  <b>{{ leaderPreviewName }}</b>
                  <span class="mono">{{ leaderPreviewSlug }}</span>
                </div>
              </div>
              <div class="ob-preview-meta">
                <span>node</span>
                <b>{{ leaderNode ? `${leaderNode.name} · ${nodeStatusLabel(leaderNode.status)}` : '未接入节点' }}</b>
              </div>
              <div class="ob-preview-meta">
                <span>runtime</span>
                <b>{{ runtimeNameOf(leaderRuntime) || '未选择' }}</b>
              </div>
              <div class="ob-preview-prompt">
                <span>prompt</span>
                <p>{{ leaderPrompt || '（使用平台默认）' }}</p>
              </div>
            </div>

            <div v-else class="ob-plate ob-preview">
              <div class="ob-plate-top"><span>项目 / 08</span><span>{{ projectPlateStatus }}</span></div>
              <div class="ob-preview-project">
                <span class="ob-project-mark">P</span>
                <div>
                  <b>{{ projectCreated?.name || projectName || DEFAULT_PROJECT_NAME }}</b>
                  <span>空项目 · 之后可添加需求 / 知识库</span>
                </div>
              </div>
              <div class="ob-preview-meta">
                <span>leader</span>
                <b>{{ leaderCreated ? `${leaderCreated.name} · ${leaderCreated.id}` : '未创建（可稍后补）' }}</b>
              </div>
              <div class="ob-preview-meta">
                <span>自动 git 记录</span>
                <b>{{ autoGit ? '已开启（默认）' : '已关闭' }}</b>
              </div>
            </div>
          </aside>

          <div v-if="step === 5" class="ob-setup" data-testid="setup-node-step">
            <div class="ob-setup-block">
              <div class="ob-setup-head">
                <span class="ob-setup-meta">{{ nodeOnlineCount }} / {{ nodes.length }} 在线</span>
              </div>
              <label class="field ob-node-field">
                <span class="field-label">agent 运行在</span>
                <SelectInput v-model="nodeId" data-testid="setup-node-select" :disabled="!nodes.length">
                  <option v-if="!nodes.length" value="">等待节点接入…</option>
                  <option v-for="node in nodes" :key="node.id" :value="node.id" :disabled="node.status !== 'online'">
                    {{ node.name }} · {{ nodeStatusLabel(node.status) }}
                  </option>
                </SelectInput>
              </label>
              <p class="ob-node-guide">
                在目标机器执行一次
                <code class="mono">ag node join --hub https://... --token &lt;token&gt; --name &lt;name&gt;</code>
                即可接入新节点（token 在 设置 → 执行节点 生成）。
              </p>
              <p v-if="!nodeUsable" class="ob-setup-warn">没有在线的执行节点：先在目标机器接入节点，或跳过这一歩稍后再创建。</p>
              <button
                class="ob-node-skip"
                type="button"
                data-testid="setup-node-skip"
                :disabled="busy"
                @click="skipNode"
              >
                稍后接入，跳过
              </button>
            </div>
          </div>

          <div v-else-if="step === 6" class="ob-setup ob-secretary-setup" data-testid="setup-secretary-step">
            <div class="ob-setup-block">
              <div v-if="secretaryCreated" class="ob-secretary-done" data-testid="setup-secretary-created">
                <div class="ob-setup-head">
                  <span class="ob-done-title"><span class="ob-done-check" aria-hidden="true">✓</span>秘书已创建</span>
                </div>
                <p class="ob-done-line">
                  {{ secretarySummary.name }} · Secretary · {{ secretarySummary.runtime }} / {{ secretarySummary.model }}
                </p>
                <p class="ob-done-meta">已建立老板房 · 已加入 {{ leaderRoomCount }} 个已有 leader 房间</p>
                <p class="ob-done-meta">Skills：{{ secretarySummary.skills.length ? secretarySummary.skills.join(' · ') : '—' }}</p>
              </div>

              <template v-else>
                <label class="field ob-secretary-name-field">
                  <span class="field-label">名称</span>
                  <span class="ob-name-row">
                    <TextInput
                      v-model="secretaryName"
                      data-testid="setup-secretary-name"
                      maxlength="120"
                      placeholder="Old Humpy"
                      autocomplete="off"
                      :disabled="secretaryBusy"
                    />
                    <Button
                      size="sm"
                      class="ob-refresh"
                      title="重新生成名称"
                      aria-label="重新生成名称"
                      data-testid="setup-secretary-refresh"
                      :disabled="secretaryNameSuggesting || secretaryBusy"
                      :loading="secretaryNameSuggesting"
                      @click="regenerateSecretaryName"
                    >
                      <Icon v-if="!secretaryNameSuggesting" name="refresh" :size="14" />
                    </Button>
                  </span>
                </label>
                <div class="form-grid ob-leader-grid">
                  <label class="field">
                    <span class="field-label">Runtime</span>
                    <SelectInput
                      v-model="secretaryRuntime"
                      data-testid="setup-secretary-runtime"
                      :disabled="!secretaryAvailable || secretaryBusy"
                    >
                      <option v-if="!readyRuntimes.length" value="">没有可用的 runtime</option>
                      <option
                        v-for="runtime in runtimes"
                        :key="runtime.id"
                        :value="runtime.id"
                        :disabled="runtime.state !== 'ready'"
                      >
                        {{ runtimeOptionLabel(runtime) }}
                      </option>
                    </SelectInput>
                  </label>
                  <label class="field">
                    <span class="field-label">Model</span>
                    <TextInput
                      v-model="secretaryModel"
                      data-testid="setup-secretary-model"
                      autocomplete="off"
                      :placeholder="secretaryIsDsh ? '继承本机 DSH 模型' : secretaryIsOpencode ? '免费默认：deepseek-v4.1-flash-free' : 'runtime 默认'"
                      :disabled="secretaryBusy"
                      @input="secretaryModelTouched = true"
                    />
                  </label>
                </div>
                <label class="field">
                  <span class="field-label">Provider</span>
                  <TextInput
                    v-model="secretaryProvider"
                    data-testid="setup-secretary-provider"
                    autocomplete="off"
                    :placeholder="secretaryIsDsh ? '继承本机 DSH provider' : secretaryIsOpencode ? 'opencode（可留空）' : '可选'"
                    :disabled="secretaryBusy"
                    @input="secretaryProviderTouched = true"
                  />
                </label>
                <p v-if="secretaryIsDsh && dshDefaultsHint" class="ob-setup-meta ob-dsh-hint">{{ dshDefaultsHint }}</p>
                <p v-if="secretaryIsOpencode" class="ob-setup-meta ob-dsh-hint">OpenCode 留空默认使用免费模型；可填 <code>opencode/&lt;model&gt;</code> 或裸模型名。</p>
                <p v-if="secretaryIsDsh && secretaryDshIncomplete" class="ob-setup-warn">
                  DSH 需要模型与 Provider 才能创建/启动。
                </p>
                <label class="field ob-prompt-field">
                  <span class="field-label">Secretary 人格（Persona）</span>
                  <Textarea
                    v-model="secretaryPrompt"
                    data-testid="setup-secretary-prompt"
                    rows="4"
                    placeholder="默认填入平台 Secretary 人格；可继续修改。"
                    :disabled="secretaryBusy"
                    @input="secretaryPromptTouched = true"
                  />
                  <span class="ob-setup-meta">固定层（平台介绍、协作流程、硬规则）由平台只读注入；这里只编辑 Secretary 人格。</span>
                </label>
                <details class="ob-fixed-layers" data-testid="setup-secretary-fixed-layers">
                  <summary>查看固定层（只读）</summary>
                  <div class="ob-fixed-layer">
                    <b>平台介绍</b>
                    <p>{{ meta.meta?.promptDefaults?.platformIntro || '—' }}</p>
                  </div>
                  <div class="ob-fixed-layer">
                    <b>协作流程</b>
                    <p>{{ meta.meta?.promptDefaults?.collaborationWorkflow || '—' }}</p>
                  </div>
                  <div class="ob-fixed-layer">
                    <b>硬规则</b>
                    <p>{{ meta.meta?.promptDefaults?.hardRules || '—' }}</p>
                  </div>
                </details>
                <div class="ob-secretary-skill">
                  <span class="field-label">Skills</span>
                  <div class="ob-skill-options">
                    <label v-if="!skillOptions.length" class="ob-skill-option">
                      <input
                        type="checkbox"
                        checked
                        disabled
                        :data-testid="`setup-secretary-skill-${DEFAULT_SECRETARY_SKILL_ID}`"
                      />
                      <span>{{ DEFAULT_SECRETARY_SKILL_NAME }}</span>
                    </label>
                    <label
                      v-for="skill in skillOptions"
                      :key="skill.id"
                      class="ob-skill-option"
                      :class="{ disabled: !skill.enabled || secretaryBusy }"
                    >
                      <input
                        type="checkbox"
                        :checked="secretarySkills.includes(skill.id)"
                        :disabled="!skill.enabled || secretaryBusy"
                        :data-testid="`setup-secretary-skill-${skill.id}`"
                        @change="toggleSecretarySkill(skill.id)"
                      />
                      <span>{{ skill.name }}</span>
                    </label>
                  </div>
                </div>
                <p v-if="!secretaryAvailable" class="ob-setup-warn">
                  没有可用 runtime，无法创建秘书。请返回上一步接入节点，或安装并登录 runtime 后重新检测。
                  <button
                    class="btn btn-quiet btn-sm ob-recheck"
                    type="button"
                    data-testid="setup-secretary-recheck"
                    :disabled="rechecking"
                    @click="recheckRuntimes"
                  >
                    {{ rechecking ? '检测中…' : '重新检测' }}
                  </button>
                </p>
              </template>
            </div>
          </div>

          <div v-else-if="step === 7" class="ob-setup" data-testid="setup-leader-step">
            <div v-if="leaderCreated" class="ob-setup-block ob-done-block" data-testid="setup-leader-created">
              <div class="ob-setup-head">
                <span class="ob-done-title"><span class="ob-done-check" aria-hidden="true">✓</span>leader 已创建</span>
                <span class="ob-setup-meta">{{ leaderCreated.name }} · {{ leaderCreated.id }}</span>
              </div>
            </div>

            <template v-else>
              <div class="ob-setup-block">
                <div class="ob-setup-head">
                  <span class="kicker">{{ leaderNode?.name || '节点' }} · runtime 检测</span>
                  <span class="ob-setup-meta">
                    {{ readyRuntimes.length }} / {{ runtimes.length }} 可用
                    <button
                      class="btn btn-quiet btn-sm ob-recheck"
                      type="button"
                      data-testid="setup-leader-recheck"
                      :disabled="rechecking"
                      @click="recheckRuntimes"
                    >
                      {{ rechecking ? '检测中…' : '重新检测' }}
                    </button>
                  </span>
                </div>
                <div class="runtime-table">
                  <div v-for="runtime in runtimes" :key="runtime.id" class="runtime-row">
                    <div>
                      <b>{{ runtime.name }}</b>
                      <span>{{ runtime.version || runtime.message || '—' }}</span>
                    </div>
                    <span class="tag" :class="{ 'tag-off': runtime.state !== 'ready' }">{{ runtimeStateLabel(runtime) }}</span>
                  </div>
                </div>
              </div>

              <div class="ob-setup-block">
                <div class="ob-setup-head">
                  <span class="ob-setup-meta">可跳过</span>
                </div>
                <div class="form-grid ob-leader-grid">
                  <label class="field">
                    <span class="field-label">名称</span>
                    <span class="ob-name-row">
                      <TextInput
                        v-model="leaderName"
                        data-testid="setup-leader-name"
                        maxlength="120"
                        placeholder="留空自动生成名字"
                        autocomplete="off"
                        :disabled="leaderCreating"
                      />
                      <Button
                        size="sm"
                        class="ob-refresh"
                        title="重新生成名称"
                        aria-label="重新生成名称"
                        data-testid="setup-leader-refresh"
                        :disabled="leaderNameSuggesting || leaderCreating"
                        :loading="leaderNameSuggesting"
                        @click="refreshLeaderName(true)"
                      >
                        <Icon v-if="!leaderNameSuggesting" name="refresh" :size="14" />
                      </Button>
                    </span>
                  </label>
                  <label class="field">
                    <span class="field-label">Node</span>
                    <SelectInput
                      v-model="leaderNodeId"
                      data-testid="setup-leader-node-select"
                      :disabled="!nodes.length || leaderCreating"
                    >
                      <option v-if="!nodes.length" value="">没有在线的执行节点</option>
                      <option
                        v-for="node in nodes"
                        :key="node.id"
                        :value="node.id"
                        :disabled="node.status !== 'online'"
                      >
                        {{ node.name }} · {{ nodeStatusLabel(node.status) }}
                      </option>
                    </SelectInput>
                  </label>
                </div>
                <p class="ob-slug-line mono" data-testid="setup-leader-slug">{{ leaderSlug || '创建时生成' }}</p>
                <div class="form-grid ob-leader-grid">
                  <label class="field">
                    <span class="field-label">Runtime</span>
                    <SelectInput
                      v-model="leaderRuntime"
                      data-testid="setup-leader-runtime"
                      :disabled="!readyRuntimes.length || leaderCreating"
                    >
                      <option v-if="!readyRuntimes.length" value="">没有可用的 runtime</option>
                      <option
                        v-for="runtime in runtimes"
                        :key="runtime.id"
                        :value="runtime.id"
                        :disabled="runtime.state !== 'ready'"
                      >
                        {{ runtimeOptionLabel(runtime) }}
                      </option>
                    </SelectInput>
                  </label>
                  <label class="field">
                    <span class="field-label">Model</span>
                    <TextInput
                      v-model="leaderModel"
                      data-testid="setup-leader-model"
                      autocomplete="off"
                      :placeholder="leaderIsDsh ? '继承本机 DSH 模型' : leaderIsOpencode ? '免费默认：deepseek-v4.1-flash-free' : 'runtime 默认'"
                      :disabled="leaderCreating"
                      @input="leaderModelTouched = true"
                    />
                  </label>
                </div>
                <label class="field">
                  <span class="field-label">Provider</span>
                  <TextInput
                    v-model="leaderProvider"
                    data-testid="setup-leader-provider"
                    autocomplete="off"
                    :placeholder="leaderIsDsh ? '继承本机 DSH provider' : leaderIsOpencode ? 'opencode（可留空）' : '可选'"
                    :disabled="leaderCreating"
                    @input="leaderProviderTouched = true"
                  />
                </label>
                <p v-if="leaderIsDsh && dshDefaultsHint" class="ob-setup-meta ob-dsh-hint">{{ dshDefaultsHint }}</p>
                <p v-if="leaderIsOpencode" class="ob-setup-meta ob-dsh-hint">OpenCode 留空默认使用免费模型；可填 <code>opencode/&lt;model&gt;</code> 或裸模型名。</p>
                <p v-if="leaderNode && readyRuntimes.length === 0" class="ob-setup-warn">
                  没有可用的 runtime。请在该节点安装并登录任一 runtime 后重新检测；也可以跳过 leader，先进入产品。
                </p>
                <p v-if="!leaderNodeUsable" class="ob-setup-warn">
                  没有在线的执行节点。请返回上一步接入节点；也可以跳过 leader。
                </p>
                <p v-if="leaderIsDsh && leaderDshIncomplete" class="ob-setup-warn">
                  DSH 需要模型与 Provider 才能创建/启动。
                </p>
                <div class="field ob-prompt-field">
                  <span class="field-label">人物模板（Persona）</span>
                  <PersonaTemplatePicker
                    v-model="leaderPersonaTemplateId"
                    :prompt="leaderPrompt"
                    role="leader"
                    test-id="setup-leader"
                    :disabled="leaderCreating"
                    @apply="applyLeaderTemplate"
                  />
                </div>
                <label class="field ob-prompt-field">
                  <span class="field-label">Leader 人格（Persona）</span>
                  <Textarea
                    v-model="leaderPrompt"
                    data-testid="setup-leader-prompt"
                    rows="4"
                    placeholder="可从上方模板预填，也可以直接写这套 Leader 的人格；留空则使用默认人格。"
                    :disabled="leaderCreating"
                    @input="leaderPromptTouched = true"
                  />
                </label>
              </div>
            </template>
          </div>

          <div v-else-if="step === 8" class="ob-setup" data-testid="setup-project-step">
            <div class="ob-setup-block">
              <div class="ob-setup-head">
                <span class="ob-setup-meta">可跳过</span>
              </div>
              <label class="field">
                <span class="field-label">项目名</span>
                <TextInput
                  v-model="projectName"
                  data-testid="setup-project-name"
                  maxlength="80"
                  placeholder="我的第一个项目"
                  autocomplete="off"
                  :disabled="projectCreating || finishing"
                />
              </label>
              <label class="ob-git">
                <input v-model="autoGit" type="checkbox" data-testid="setup-project-git" :disabled="projectCreating || finishing" />
                <span>用 git 自动记录数据目录（不上传云端）</span>
              </label>
              <p v-if="projectCreated" class="ob-setup-meta">项目已创建；可重试完成引导。</p>
            </div>
          </div>
        </section>
      </div>
    </div>

    <footer class="ob-foot">
      <span class="ob-foot-meta">MIT · 自托管 · 多 runtime</span>
      <div class="ob-actions">
        <Button variant="quiet" data-testid="setup-prev" :disabled="step === 1 || busy" @click="goPrev">上一步</Button>
        <template v-if="intro">
          <Button variant="solid" data-testid="setup-next" :disabled="busy" @click="goTo(step + 1)">下一步</Button>
        </template>
        <template v-else-if="step === 5">
          <Button
            variant="solid"
            data-testid="setup-node-continue"
            :disabled="!nodeUsable"
            @click="continueNode"
          >
            {{ nodeUsable ? '继续' : '等待节点接入' }}
          </Button>
        </template>
        <template v-else-if="step === 6">
          <Button
            variant="solid"
            data-testid="setup-secretary-create"
            :disabled="secretaryPrimaryDisabled"
            :loading="secretaryBusy"
            @click="handleSecretaryPrimary"
          >
            {{ secretaryPrimaryLabel }}
          </Button>
        </template>
        <template v-else-if="step === 7">
          <Button
            v-if="!leaderCreated || !leaderStarted"
            data-testid="setup-leader-skip"
            :disabled="leaderCreating"
            @click="skipLeader"
          >
            跳过此步
          </Button>
          <Button
            variant="solid"
            data-testid="setup-leader-create"
            :disabled="leaderPrimaryDisabled"
            :loading="leaderCreating"
            @click="handleLeaderPrimary"
          >
            {{ leaderPrimaryLabel }}
          </Button>
        </template>
        <template v-else>
          <Button
            data-testid="setup-project-skip"
            :disabled="projectCreating || finishing"
            @click="skipProject"
          >
            跳过此步
          </Button>
          <Button
            variant="solid"
            data-testid="setup-project-create"
            :disabled="projectCreating || finishing"
            :loading="projectCreating || finishing"
            @click="handleProjectPrimary"
          >
            {{ projectButtonLabel }}
          </Button>
        </template>
      </div>
    </footer>
  </div>
</template>

<style scoped>
.onboard {
  height: 100vh;
  height: 100dvh;
}

.ob-scroll {
  min-height: 0;
  align-items: flex-start;
}

.ob-wrap {
  width: 100%;
  margin: auto 0;
}

.setup-error-bar {
  width: min(1180px, calc(100% - var(--space-7)));
  margin: var(--space-3) auto 0;
  padding: var(--space-2) var(--space-3);
  border: 1px solid var(--red);
  background: var(--red-soft);
  color: var(--red);
  font-size: 11px;
  line-height: 1.6;
  border-radius: 6px;
}

.ob-title:focus {
  outline: none;
}

.ob-dsh-hint {
  display: block;
  margin-top: var(--space-2);
  line-height: 1.6;
}

.ob-secretary-done,
.ob-done-block {
  display: grid;
  gap: var(--space-1-5);
  padding: var(--space-3) 0 var(--space-1);
}

.ob-done-title {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-5);
  font-family: var(--serif);
  font-size: 18px;
  font-weight: 500;
  color: var(--ink);
}

.ob-done-check {
  display: inline-grid;
  place-items: center;
  width: 18px;
  height: 18px;
  border-radius: 50%;
  border: 1px solid var(--copper);
  color: var(--copper);
  font-size: 11px;
  line-height: 1;
}

.ob-done-line {
  margin: 0;
  font-size: 12.5px;
  color: var(--ink-2);
  line-height: 1.6;
  overflow-wrap: anywhere;
}

.ob-done-meta {
  margin: 0;
  font-size: 10.5px;
  color: var(--muted);
  line-height: 1.6;
}

.ob-secretary-setup .ob-leader-grid {
  margin-top: var(--space-1);
}

details.ob-fixed-layers {
  border: 1px solid var(--hair);
  border-radius: 6px;
  background: var(--sheet-2);
  padding: var(--space-2-5) var(--space-3);
  font-size: 11px;
  line-height: 1.6;
  color: var(--ink-2);
}
details.ob-fixed-layers > summary {
  cursor: pointer;
  font-weight: 500;
  color: var(--ink);
}
.ob-fixed-layer { margin-top: var(--space-2); }
.ob-fixed-layer b { display: block; font-size: 11.5px; }
.ob-fixed-layer p { margin: var(--space-0-5) 0 0; white-space: pre-wrap; word-break: break-word; }

@media (max-width: 720px) {
  .setup-error-bar {
    width: calc(100% - var(--space-8));
    margin-top: var(--space-2);
  }
}
</style>
