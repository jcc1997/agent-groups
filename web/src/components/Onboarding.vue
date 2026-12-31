<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ApiError, errorMessage } from '../api/client'
import { runtimeDisplayName, normalizeRuntimeId } from '../api/meta'
import {
  issueNodeJoinToken,
  listNodes,
  refreshNodeModels,
  renameNode,
  type ExecutionNode,
  type NodeJoinToken,
  type NodeRuntimeCapability,
} from '../api/nodes'
import { createCoS as apiCreateCoS } from '../api/cos'
import { patchSettings } from '../api/settings'
import type { CoSInfo, CreateCoSInput, RuntimeState } from '../api/types'
import {
  modelErrorForRuntime,
  modelHintForRuntime,
  modelOptionsForRuntime,
  modelSourceForRuntime,
  nodeRuntimeOptions,
  type NodeRuntimeOption,
} from '../lib/nodeRuntimes'
import { useCoSStore } from '../stores/cos'
import { useMetaStore } from '../stores/meta'
import { useUiStore } from '../stores/ui'
import Button from './ui/Button.vue'
import Icon from './ui/Icon.vue'
import InfoCarousel from './ui/InfoCarousel.vue'
import ModelPicker from './ui/ModelPicker.vue'
import SelectInput from './ui/SelectInput.vue'
import TextInput from './ui/TextInput.vue'

/**
 * Two-step first-run setup (PRD 4.6 ①):
 *
 *   1 / 2  接入 Node: Hub + Node explainer carousel, real Hub info (version,
 *          data dir), the Node list with inline rename and per-node runtime
 *          info, plus an optional "+ 接入更多 node" join flow
 *   2 / 2  创建 Chief of Stuffs: CoS explainer carousel and a 3-column form
 *          (name + node, runtime, model), create and start the CoS
 *
 * Finishing writes `{onboarding:{completed:true}}` (PATCH /settings; the hub
 * refuses without a cos → 409 COS_REQUIRED), reloads `/meta` and `/cos`, then
 * enters the shell at `/rooms`. Existing CoS rows resume in place: started
 * ones complete onboarding, created/stopped/error ones stay on step 2 and can
 * retry start or save a changed machine/runtime/model first.
 */
const router = useRouter()
const meta = useMetaStore()
const cos = useCoSStore()
const ui = useUiStore()

const TOTAL_STEPS = 2
const DEFAULT_COS_NAME = 'Old Humpy'
const NAME_MAX_LEN = 120
const PROGRESS_KEY = 'ag.onboarding.progress.v2'
const LEGACY_PROGRESS_KEY = 'ag.onboarding.progress'

interface SavedSetupProgress {
  step?: number
  nodeId?: string
  runtime?: string
  model?: string
  name?: string
}

function parseProgress(raw: string | null): SavedSetupProgress | null {
  if (!raw) return null
  try {
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return null
    const record = parsed as Record<string, unknown>
    const progress: SavedSetupProgress = {}
    if (record.step === 1 || record.step === 2) progress.step = record.step
    if (typeof record.nodeId === 'string') progress.nodeId = record.nodeId
    if (typeof record.runtime === 'string') progress.runtime = record.runtime
    if (typeof record.model === 'string') progress.model = record.model
    if (typeof record.name === 'string') progress.name = record.name
    return progress
  } catch {
    return null
  }
}

function readProgress(): SavedSetupProgress | null {
  // localStorage is shared across tabs and survives closing the browser, so a
  // reopened setup resumes from the saved step instead of starting over.
  try {
    const fromLocal = parseProgress(localStorage.getItem(PROGRESS_KEY))
    if (fromLocal) return fromLocal
  } catch {
    // localStorage unavailable: try the session mirror below.
  }
  try {
    const raw = sessionStorage.getItem(PROGRESS_KEY)
    const fromSession = parseProgress(raw)
    if (!fromSession) return null
    // Migrate a tab that still holds pre-upgrade session-only progress.
    try {
      if (raw) localStorage.setItem(PROGRESS_KEY, raw)
    } catch {
      // Keep using sessionStorage when localStorage is disabled.
    }
    return fromSession
  } catch {
    return null
  }
}

function persistProgress(): void {
  const raw = JSON.stringify({
    step: step.value,
    nodeId: nodeId.value,
    runtime: cosRuntime.value,
    model: cosModel.value,
    name: cosName.value,
  })
  try {
    localStorage.setItem(PROGRESS_KEY, raw)
  } catch {
    // Private mode / disabled localStorage: the session mirror still covers refresh.
  }
  try {
    sessionStorage.setItem(PROGRESS_KEY, raw)
  } catch {
    // Storage disabled: setup still works, just without resume.
  }
}

function clearProgress(): void {
  try {
    localStorage.removeItem(PROGRESS_KEY)
    localStorage.removeItem(LEGACY_PROGRESS_KEY)
  } catch {
    // localStorage unavailable.
  }
  try {
    sessionStorage.removeItem(PROGRESS_KEY)
    sessionStorage.removeItem(LEGACY_PROGRESS_KEY)
  } catch {
    // sessionStorage unavailable.
  }
}

const savedProgress = readProgress()
const step = ref(savedProgress?.step === 2 ? 2 : 1)
const setupError = ref('')
const nodeError = ref('')
const titleEl = ref<HTMLElement | null>(null)
/** True once the initial /meta + /nodes + /cos load has finished. */
const initialized = ref(false)
/** Suppresses form watchers while we hydrate the form programmatically. */
const initializing = ref(true)

const stepLabel = computed(() => `${step.value} / ${TOTAL_STEPS}`)
const progress = computed(() => (step.value / TOTAL_STEPS) * 100)
const currentError = computed(() => setupError.value || nodeError.value)

function focusTitle(): void {
  void nextTick(() => titleEl.value?.focus({ preventScroll: true }))
}

function errorCode(cause: unknown): string {
  return cause instanceof ApiError ? cause.code : ''
}

/* -------------------------------------------------------------------------- */
/* Execution nodes (/nodes)                                                    */
/* -------------------------------------------------------------------------- */

const nodes = ref<ExecutionNode[]>([])
const nodeId = ref(savedProgress?.nodeId ?? '')
/** Machine selected for the existing CoS when the page opened (diff baseline). */
const initialNodeId = ref('')

function machineStatusLabel(status: ExecutionNode['status']): string {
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

function isSelectableNode(node: ExecutionNode | null | undefined): boolean {
  return Boolean(node && node.status === 'online' && !node.revokedAt)
}

/** A node is usable when it is online, not revoked, and advertises a runtime. */
function isUsableNode(node: ExecutionNode | null | undefined): boolean {
  return isSelectableNode(node) && Boolean(node?.runtimes.length)
}

function isMacPlatform(platform: string): boolean {
  return /darwin|mac|macos/i.test(platform || '')
}

function machineLabel(node: ExecutionNode | null): string {
  if (!node) return '这台 Mac'
  if (node.local === true) return isMacPlatform(node.platform) ? '这台 Mac' : '本机'
  const name = node.name?.trim() || ''
  if (isMacPlatform(node.platform)) {
    return !name || name === '这台 Mac' ? '这台 Mac' : `这台 Mac（${name}）`
  }
  return name || '本机'
}

function machineOptionLabel(node: ExecutionNode): string {
  const label = machineLabel(node)
  const name = node.name?.trim() || ''
  const withName = name && !label.includes(name) ? `${label} · ${name}` : label
  return `${withName} · ${machineStatusLabel(node.status)}`
}

const usableOnlineNodes = computed(() => nodes.value.filter((node) => isUsableNode(node)))
const hasUsableRuntime = computed(() => usableOnlineNodes.value.length > 0)

/**
 * The local machine candidate. Additive `local: true` from the node registry
 * is preferred; old hubs fall back to the first online non-revoked node or
 * nodes[0] (the same machine the hub runs on).
 */
const localNode = computed<ExecutionNode | null>(() => {
  const active = nodes.value.filter((node) => node.status !== 'revoked' && !node.revokedAt)
  return (
    active.find((node) => node.local === true) ??
    active.find((node) => node.status === 'online') ??
    active[0] ??
    nodes.value[0] ??
    null
  )
})
const localNodeOnline = computed(() => Boolean(localNode.value?.status === 'online'))
const activeNodes = computed(() =>
  nodes.value.filter((node) => node.status !== 'revoked' && !node.revokedAt),
)

const selectedNode = computed<ExecutionNode | null>(
  () => nodes.value.find((node) => node.id === nodeId.value) ?? null,
)
const selectedNodeUsable = computed(() => isUsableNode(selectedNode.value))

async function loadNodes(): Promise<void> {
  try {
    const next = await listNodes()
    nodes.value = next
    nodeError.value = ''
  } catch (cause) {
    nodeError.value = `读取执行节点失败：${errorMessage(cause)}`
  }
}

/* -------------------------------------------------------------------------- */
/* Node list cards: display name + inline rename (real PATCH /nodes/{id})      */
/* -------------------------------------------------------------------------- */

function nodeIsLocal(node: ExecutionNode): boolean {
  return node.id === localNode.value?.id
}

function nodeDisplayName(node: ExecutionNode): string {
  return node.name?.trim() || '未命名节点'
}

function nodeInitial(node: ExecutionNode): string {
  return nodeDisplayName(node).charAt(0)
}

const renamingId = ref('')
const renameValue = ref('')
const renameSaving = ref(false)
const renameError = ref('')

function startNodeRename(node: ExecutionNode): void {
  renamingId.value = node.id
  renameValue.value = nodeDisplayName(node)
  renameError.value = ''
}

function cancelNodeRename(): void {
  renamingId.value = ''
  renameValue.value = ''
  renameError.value = ''
}

async function saveNodeRename(node: ExecutionNode): Promise<void> {
  if (renameSaving.value) return
  const next = renameValue.value.trim()
  if (!next) {
    renameError.value = '名称不能为空。'
    return
  }
  if (next === node.name) {
    cancelNodeRename()
    return
  }
  renameSaving.value = true
  renameError.value = ''
  try {
    const updated = await renameNode(node.id, next)
    if (updated) {
      nodes.value = nodes.value.map((item) => (item.id === updated.id ? updated : item))
    } else {
      await loadNodes()
    }
    cancelNodeRename()
    ui.toast('Node 已改名')
  } catch (cause) {
    renameError.value = errorMessage(cause)
    ui.toast(`改名失败：${renameError.value}`, 'error')
  } finally {
    renameSaving.value = false
  }
}

/** Keep the current usable node; otherwise choose the best online candidate. */
function ensureSelectedNodeValid(): boolean {
  const current = nodes.value.find((node) => node.id === nodeId.value)
  if (isSelectableNode(current)) return false
  const localUsable = usableOnlineNodes.value.find((node) => node.id === localNode.value?.id)
  const fallback =
    localUsable ??
    usableOnlineNodes.value[0] ??
    localNode.value ??
    nodes.value.find((node) => isSelectableNode(node)) ??
    nodes.value[0] ??
    null
  const nextId = fallback?.id ?? ''
  if (nextId === nodeId.value) return false
  nodeId.value = nextId
  return true
}

function defaultNodeForSetup(existing: CoSInfo | null): ExecutionNode | null {
  const preferredId = existing?.agent.nodeId ?? savedProgress?.nodeId ?? ''
  const preferred = preferredId ? nodes.value.find((node) => node.id === preferredId) : undefined
  if (preferred) return preferred
  const localUsable = usableOnlineNodes.value.find((node) => node.id === localNode.value?.id)
  return (
    localUsable ??
    usableOnlineNodes.value[0] ??
    localNode.value ??
    nodes.value.find((node) => isSelectableNode(node)) ??
    nodes.value[0] ??
    null
  )
}

/* -------------------------------------------------------------------------- */
/* Runtime detection overview (step 1)                                         */
/* -------------------------------------------------------------------------- */

interface RuntimeOverviewItem {
  id: string
  name: string
  state: RuntimeState
  version?: string
  modelCount: number
  hint: string
  usable: boolean
}

function runtimeStateLabel(state: RuntimeState): string {
  switch (state) {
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

function runtimeNameOf(id: string): string {
  if (!id) return ''
  return meta.runtimes.find((runtime) => runtime.id === id)?.name || runtimeDisplayName(id)
}

function runtimeOptionLabel(runtime: NodeRuntimeOption): string {
  return runtime.state === 'ready' ? `${runtime.name} · 可用` : `${runtime.name} · ${runtimeStateLabel(runtime.state)}`
}

function normalizeRuntimeChoice(value: unknown): string {
  if (typeof value !== 'string') return ''
  const trimmed = value.trim()
  if (!trimmed) return ''
  const lower = trimmed.toLowerCase()
  const known = meta.runtimes.find(
    (runtime) => runtime.id.toLowerCase() === lower || runtime.name.toLowerCase() === lower,
  )
  if (known) return known.id
  const displayMatch = ['dsh', 'codex', 'claude', 'pi', 'opencode', 'fake'].find(
    (id) => runtimeDisplayName(id).toLowerCase() === lower,
  )
  return displayMatch ?? normalizeRuntimeId(trimmed)
}

function runtimeCapHint(capability: NodeRuntimeCapability): string {
  if (capability.modelsStatus === 'error') {
    return capability.modelsError
      ? `模型获取失败：${capability.modelsError}`
      : '模型列表获取失败'
  }
  if (capability.modelsStatus === 'unsupported' || capability.modelsSource === 'none') {
    return '不支持自动获取模型列表'
  }
  if (capability.modelsSource === 'probe') return '模型列表来自节点实测'
  if (capability.modelsSource === 'catalog') return '模型列表为候选目录'
  return ''
}

function runtimeOverviewFor(node: ExecutionNode | null): RuntimeOverviewItem[] {
  const caps = node?.runtimes ?? []
  const capById = new Map(caps.map((cap) => [cap.id, cap]))
  const nodeOnline = Boolean(node && node.status === 'online' && !node.revokedAt)
  const items: RuntimeOverviewItem[] = []
  const seen = new Set<string>()

  // Known runtimes keep the hub's detected state unless the node itself
  // advertises the runtime capability (then it is necessarily ready).
  for (const runtime of meta.runtimes) {
    const cap = capById.get(runtime.id)
    if (cap) {
      seen.add(runtime.id)
      items.push({
        id: runtime.id,
        name: runtime.name || runtimeNameOf(runtime.id),
        state: 'ready',
        version: cap.version ?? runtime.version,
        modelCount: cap.models?.length ?? 0,
        hint: runtimeCapHint(cap),
        usable: nodeOnline,
      })
      continue
    }
    // With a live node, a globally "ready" runtime the node did not report
    // is not selectable there; only surface the explanatory non-ready states.
    if (node && runtime.state === 'ready') continue
    items.push({
      id: runtime.id,
      name: runtime.name || runtimeNameOf(runtime.id),
      state: runtime.state,
      version: runtime.version,
      modelCount: runtime.models.length,
      hint: runtime.message?.trim() || '',
      usable: false,
    })
  }
  for (const cap of caps) {
    if (seen.has(cap.id)) continue
    items.push({
      id: cap.id,
      name: runtimeNameOf(cap.id),
      state: 'ready',
      version: cap.version,
      modelCount: cap.models?.length ?? 0,
      hint: runtimeCapHint(cap),
      usable: nodeOnline,
    })
  }
  return items
}

const localRuntimeOverview = computed(() => runtimeOverviewFor(localNode.value))
const runtimeOverviewByNode = computed(
  () => new Map(nodes.value.map((node) => [node.id, runtimeOverviewFor(node)])),
)

const noRuntimeMessage = computed(() => {
  if (hasUsableRuntime.value) return ''
  const node = localNode.value
  if (!node) return '还没有检测到执行节点，也没有可用 Runtime。'
  if (!localNodeOnline.value) return '本机节点离线，暂时没有可用 Runtime。请确认 Hub 和本机节点正在运行后重新检测。'
  return '已接入本机，但没有检测到可用 Runtime。'
})

const installHints = computed<string[]>(() => {
  if (hasUsableRuntime.value) return []
  const hints: string[] = []
  const node = localNode.value
  if (!node) hints.push('确认 Hub 正在运行；Hub 会自动接入本机。')
  else if (!localNodeOnline.value) hints.push('本机节点当前离线：启动 Hub 或本机节点后会自动重新接入。')
  else hints.push('安装并登录任一 Runtime（如 Claude Code、Codex、DSH、Pi、OpenCode）。')
  for (const item of localRuntimeOverview.value) {
    if (item.state === 'missing') hints.push(`${item.name} 未安装：安装并登录后重新检测。`)
    else if (item.state === 'unsupported') hints.push(`${item.name} 版本不支持：升级后重新检测。`)
    else if (item.state === 'error') hints.push(`${item.name} 检测异常${item.hint ? `：${item.hint}` : ''}。`)
  }
  return [...new Set(hints)]
})

/* -------------------------------------------------------------------------- */
/* Recheck / join another machine (optional)                                   */
/* -------------------------------------------------------------------------- */

const rechecking = ref(false)

function runtimeNeedsModelRefresh(runtime: NodeRuntimeCapability): boolean {
  if (runtime.modelsStatus === 'error') return true
  if (runtime.modelsStatus === 'unsupported' || runtime.modelsSource === 'none') return false
  return !runtime.models?.length
}

function needsModelRefresh(node: ExecutionNode | null | undefined): node is ExecutionNode {
  return Boolean(
    node && isSelectableNode(node) && node.modelsRefresh && node.runtimes.some(runtimeNeedsModelRefresh),
  )
}

async function recheckRuntimes(): Promise<void> {
  if (rechecking.value) return
  rechecking.value = true
  setupError.value = ''
  try {
    await Promise.all([meta.load(true), loadNodes()])
    // Refresh models for the local machine and the machine currently selected
    // on step 2 (may be another node), without duplicating the same node.
    const candidates: ExecutionNode[] = []
    for (const node of [localNode.value, selectedNode.value]) {
      if (needsModelRefresh(node) && !candidates.some((candidate) => candidate.id === node.id)) {
        candidates.push(node)
      }
    }
    let modelsRefreshed = false
    for (const candidate of candidates) {
      try {
        await refreshNodeModels(candidate.id)
        modelsRefreshed = true
      } catch (cause) {
        ui.toast(`模型列表刷新失败：${errorMessage(cause)}`, 'error')
      }
    }
    if (modelsRefreshed) await loadNodes()
    ensureSelectedNodeValid()
    if (meta.error) ui.toast(`Runtime 检测失败：${meta.error}`, 'error')
    else if (hasUsableRuntime.value) ui.toast('已重新检测，Runtime 可用', 'info')
    else ui.toast('已重新检测，仍没有可用 Runtime', 'info')
  } finally {
    rechecking.value = false
  }
}

const joinOpen = ref(false)
const joinLoading = ref(false)
const joinError = ref('')
const joinToken = ref<NodeJoinToken | null>(null)
const copyState = ref<'token' | 'command' | ''>('')
let copyTimer: number | undefined
let joinPollTimer: number | undefined

const hubURL = computed(() => {
  if (meta.meta?.publicUrl) return meta.meta.publicUrl
  return `${window.location.protocol}//${window.location.host}`
})
const joinCommand = computed(() => {
  const token = joinToken.value?.token || '<token>'
  return `ag node join --hub ${hubURL.value} --token ${token} --name <node-name>`
})

async function generateJoinToken(): Promise<void> {
  if (joinLoading.value) return
  joinLoading.value = true
  joinError.value = ''
  copyState.value = ''
  try {
    joinToken.value = await issueNodeJoinToken()
  } catch (cause) {
    joinToken.value = null
    joinError.value = `生成加入 token 失败：${errorMessage(cause)}`
  } finally {
    joinLoading.value = false
  }
}

function stopJoinPoll(): void {
  if (joinPollTimer !== undefined) {
    window.clearInterval(joinPollTimer)
    joinPollTimer = undefined
  }
}

/** While the join instructions are open, refresh /nodes so a newly joined
 * machine appears as a second card in the Node list without a page reload. */
function startJoinPoll(): void {
  stopJoinPoll()
  joinPollTimer = window.setInterval(() => {
    if (!busy.value) void loadNodes()
  }, 4000)
}

async function toggleJoinPanel(): Promise<void> {
  joinOpen.value = !joinOpen.value
  if (joinOpen.value) {
    startJoinPoll()
    if (!joinToken.value) await generateJoinToken()
  } else {
    stopJoinPoll()
  }
}

async function copyText(text: string, kind: 'token' | 'command'): Promise<void> {
  try {
    if (!navigator.clipboard?.writeText) throw new Error('clipboard unavailable')
    await navigator.clipboard.writeText(text)
    copyState.value = kind
    if (copyTimer !== undefined) window.clearTimeout(copyTimer)
    copyTimer = window.setTimeout(() => {
      copyState.value = ''
    }, 2200)
  } catch {
    ui.toast('复制失败，请手动选择文本复制。', 'error')
  }
}

function copyJoinToken(): void {
  const token = joinToken.value?.token
  if (token) void copyText(token, 'token')
}

function copyJoinCommand(): void {
  if (joinToken.value) void copyText(joinCommand.value, 'command')
}

/* -------------------------------------------------------------------------- */
/* Step 2 · machine / runtime / model / name                                   */
/* -------------------------------------------------------------------------- */

const cosName = ref(savedProgress?.name?.trim() ? savedProgress.name : DEFAULT_COS_NAME)
const cosRuntime = ref('')
const cosModel = ref('')
/** Derived provider (DSH/OpenCode defaults); not a separate form field. */
const cosProvider = ref('')
const cosModelTouched = ref(false)
const cosModelRefreshError = ref('')
const modelsRetrying = ref(false)
const cosBusy = ref(false)
const finishing = ref(false)
const lastStartError = ref('')
const busy = computed(() => cosBusy.value || finishing.value)

const cosNameForSubmit = computed(() => cosName.value.trim() || DEFAULT_COS_NAME)
const nameError = computed(() =>
  cosName.value.trim().length > NAME_MAX_LEN ? `名字不能超过 ${NAME_MAX_LEN} 个字符` : '',
)

/** Runtime choices come only from the selected node's reported capabilities. */
const runtimeChoices = computed<NodeRuntimeOption[]>(() =>
  nodeRuntimeOptions(selectedNode.value ?? undefined, meta.runtimes),
)

const runtimeSelectOptions = computed<NodeRuntimeOption[]>(() => {
  const list = runtimeChoices.value
  if (cosRuntime.value && !list.some((runtime) => runtime.id === cosRuntime.value)) {
    // Keep an existing CoS's runtime visible even when its node no longer
    // advertises it (the user can still retry start or pick another runtime).
    const fallback: NodeRuntimeOption = {
      id: cosRuntime.value,
      name: runtimeNameOf(cosRuntime.value) || cosRuntime.value,
      state: 'ready',
      stateRaw: 'ready',
      models: [],
    }
    return [fallback, ...list]
  }
  return list
})

const activeCosRuntime = computed<NodeRuntimeOption | undefined>(() =>
  runtimeChoices.value.find((runtime) => runtime.id === cosRuntime.value),
)
const cosModelOptions = computed(() => modelOptionsForRuntime(activeCosRuntime.value))
const cosModelHint = computed(() => modelHintForRuntime(activeCosRuntime.value))
const cosModelSource = computed(() => modelSourceForRuntime(activeCosRuntime.value))
const cosModelError = computed(() =>
  modelErrorForRuntime(activeCosRuntime.value, cosModelRefreshError.value, nodeError.value),
)
const cosModelPlaceholder = computed(() => {
  if (cosRuntime.value === 'dsh') return '继承节点本机 DSH 默认模型'
  if (cosRuntime.value === 'opencode') return '免费默认：deepseek-v4.1-flash-free'
  return 'runtime 默认'
})

function runtimeDefaults(runtimeId: string): { model: string; provider: string } {
  if (runtimeId === 'dsh') {
    const defaults = meta.meta?.dshDefaults
    return { model: defaults?.model ?? '', provider: defaults?.provider ?? '' }
  }
  if (runtimeId === 'opencode') {
    // OpenCode's zero-config default is a FREE model; show it so the choice is
    // explicit and an operator can swap it (or clear the model to use default).
    return { model: 'deepseek-v4.1-flash-free', provider: 'opencode' }
  }
  return { model: '', provider: '' }
}

function defaultModelForRuntime(runtimeId: string): string {
  const defaults = runtimeDefaults(runtimeId)
  const options = modelOptionsForRuntime(runtimeChoices.value.find((runtime) => runtime.id === runtimeId))
  if (defaults.model && (!options.length || options.some((option) => option.id === defaults.model))) {
    return defaults.model
  }
  return options[0]?.id ?? defaults.model
}

function applyRuntimeDefaults(runtimeId: string): void {
  const defaults = runtimeDefaults(runtimeId)
  cosProvider.value = defaults.provider
  cosModelTouched.value = false
  cosModel.value = defaultModelForRuntime(runtimeId)
}

function applyMachineDefaults(): void {
  const nextRuntime =
    runtimeChoices.value.find((runtime) => runtime.state === 'ready')?.id ??
    runtimeChoices.value[0]?.id ??
    ''
  if (cosRuntime.value !== nextRuntime) cosRuntime.value = nextRuntime
  applyRuntimeDefaults(nextRuntime)
}

function ensureRuntimeAvailable(): void {
  if (cos.info && cosRuntime.value) return
  const choices = runtimeChoices.value
  if (choices.some((runtime) => runtime.id === cosRuntime.value && runtime.state === 'ready')) {
    if (!cosModelTouched.value && !cosModel.value) applyRuntimeDefaults(cosRuntime.value)
    return
  }
  const next = choices.find((runtime) => runtime.state === 'ready')?.id ?? choices[0]?.id ?? ''
  cosRuntime.value = next
  applyRuntimeDefaults(next)
}

const dshDefaultsHint = computed(() => {
  const defaults = meta.meta?.dshDefaults
  if (!defaults || (!defaults.model && !defaults.provider)) return ''
  const pair = [defaults.provider, defaults.model].filter(Boolean).join(' / ')
  return `DSH 留空可继承节点本机配置：${pair}${
    defaults.credentialsAvailable === false ? '（未检测到本机凭据）' : ''
  }。`
})

async function retryModels(): Promise<void> {
  if (modelsRetrying.value) return
  modelsRetrying.value = true
  cosModelRefreshError.value = ''
  try {
    const node = selectedNode.value
    if (node?.modelsRefresh) {
      try {
        await refreshNodeModels(node.id, cosRuntime.value || undefined)
      } catch (cause) {
        cosModelRefreshError.value = `模型列表刷新失败：${errorMessage(cause)}`
      }
    }
    await loadNodes()
  } finally {
    modelsRetrying.value = false
  }
}

/* -------------------------------------------------------------------------- */
/* Existing CoS status and config projection                                   */
/* -------------------------------------------------------------------------- */

interface ExistingCosConfig {
  runtime: string
  model: string
  provider: string
  nodeId: string
  name: string
}

function readCosConfig(info: CoSInfo): ExistingCosConfig {
  const effective = info.effectiveConfig
  const config = info.config || {}
  const runtime = normalizeRuntimeChoice(
    effective?.runtime ??
      (typeof config.runtime === 'string' ? config.runtime : undefined) ??
      info.agent.runtime,
  )
  const model = (
    info.agent.model ||
    effective?.model ||
    (typeof config.model === 'string' ? config.model : '')
  ).trim()
  const provider = (
    info.agent.provider ||
    effective?.provider ||
    (typeof config.provider === 'string' ? config.provider : '')
  ).trim()
  return {
    runtime,
    model,
    provider,
    nodeId: info.agent.nodeId ?? '',
    name: info.agent.name?.trim() || DEFAULT_COS_NAME,
  }
}

function existingCosConfig(): ExistingCosConfig {
  if (!cos.info) return { runtime: '', model: '', provider: '', nodeId: '', name: '' }
  return readCosConfig(cos.info)
}

function applyExistingCoS(info: CoSInfo): void {
  const current = readCosConfig(info)
  cosName.value = current.name
  cosRuntime.value = current.runtime
  cosModel.value = current.model
  cosProvider.value = current.provider
  cosModelTouched.value = true
}

const cosStatusRaw = computed(() => {
  const raw = cos.info?.agent.statusRaw?.trim().toLowerCase() ?? ''
  return raw || (cos.info?.agent.status ?? '').toLowerCase()
})

/** Started statuses are idle/running (old rows already running are adopted). */
const cosStarted = computed(() => {
  const info = cos.info
  if (!info) return false
  const raw = cosStatusRaw.value
  if (raw) return raw === 'idle' || raw === 'running' || raw === 'ready' || raw === 'working'
  return info.agent.status === 'idle' || info.agent.status === 'busy'
})

const cosStatusLabel = computed(() => {
  if (!cos.info) return '未创建'
  switch (cosStatusRaw.value) {
    case 'idle':
    case 'running':
    case 'ready':
    case 'working':
      return '运行中'
    case 'created':
      return '已创建，尚未启动'
    case 'starting':
      return '启动中'
    case 'stopped':
      return '已停止'
    case 'error':
    case 'failed':
      return '启动失败'
    case 'archived':
      return '已归档'
    default:
      return cosStatusRaw.value || '状态未知'
  }
})

const cosFailureReason = computed(() => {
  if (!cos.info || cosStarted.value) return ''
  const local = lastStartError.value.trim()
  if (local) return local
  return (cos.info.agent.lastError || '').trim()
})

const cosStatusTitle = computed(() => {
  if (!cos.info) return ''
  if (cosStarted.value) return 'CoS 已启动'
  if (lastStartError.value || cosStatusRaw.value === 'error' || cosStatusRaw.value === 'failed') {
    return '已创建但启动失败'
  }
  switch (cosStatusRaw.value) {
    case 'created':
      return 'CoS 已创建，尚未启动'
    case 'stopped':
      return 'CoS 已停止'
    case 'starting':
      return 'CoS 正在启动'
    default:
      return '已有 CoS'
  }
})

const cosStatusDetail = computed(() => {
  if (!cos.info) return ''
  if (cosStarted.value) return 'CoS 已启动，可以完成设置并进入房间。'
  switch (cosStatusRaw.value) {
    case 'created':
      return 'CoS 已创建但尚未启动，可直接重试启动；如果换了模型或机器，会先保存配置再启动。'
    case 'starting':
      return 'CoS 正在启动，请稍候再试。'
    case 'stopped':
      return 'CoS 已停止，可重新启动；也可换模型后再启动。'
    case 'error':
    case 'failed':
      return 'CoS 启动失败，可重试启动；也可换模型后再试。'
    default:
      return `当前状态：${cosStatusLabel.value}`
  }
})

/** Config changes relative to the CoS loaded from the hub. */
function buildExistingConfigPatch(): Record<string, unknown> {
  if (!cos.info) return {}
  const current = existingCosConfig()
  const patch: Record<string, unknown> = {}
  if (cosNameForSubmit.value !== current.name) patch.name = cosNameForSubmit.value
  if (cosRuntime.value && cosRuntime.value !== current.runtime) patch.runtime = cosRuntime.value
  if (cosModel.value.trim() !== current.model) patch.model = cosModel.value.trim()
  if (nodeId.value && nodeId.value !== initialNodeId.value) patch.nodeId = nodeId.value
  if (patch.runtime && cosProvider.value.trim()) patch.provider = cosProvider.value.trim()
  return patch
}

function buildCoSInput(): CreateCoSInput {
  const node = selectedNode.value
  return {
    name: cosNameForSubmit.value,
    nodeId: node && isSelectableNode(node) ? node.id : undefined,
    runtime: cosRuntime.value,
    model: cosModel.value.trim() || undefined,
    provider: cosProvider.value.trim() || undefined,
  }
}

const cosPrimaryLabel = computed(() => {
  if (cosBusy.value) return cos.info && !cosStarted.value ? '启动中…' : '创建中…'
  if (finishing.value) return '保存中…'
  if (cos.info) {
    if (cosStarted.value) return '完成设置并进入'
    return Object.keys(buildExistingConfigPatch()).length > 0 ? '保存配置并启动' : '重试启动'
  }
  return '创建并开始'
})

const cosPrimaryDisabled = computed(() => {
  if (busy.value) return true
  if (nameError.value) return true
  if (cos.info) {
    if (cosStarted.value) return false
    if (!cosRuntime.value.trim() || !nodeId.value) return true
    return cosStatusRaw.value === 'starting'
  }
  if (!hasUsableRuntime.value) return true
  if (!selectedNodeUsable.value) return true
  return !activeCosRuntime.value || activeCosRuntime.value.state !== 'ready'
})

/* -------------------------------------------------------------------------- */
/* Actions: step navigation / create / start / complete                        */
/* -------------------------------------------------------------------------- */

function goPrev(): void {
  if (busy.value || step.value <= 1) return
  setupError.value = ''
  step.value = 1
  focusTitle()
}

async function nextStep(): Promise<void> {
  if (busy.value || rechecking.value || !hasUsableRuntime.value) return
  setupError.value = ''
  if (!selectedNodeUsable.value) {
    const nextNode =
      usableOnlineNodes.value.find((node) => node.id === localNode.value?.id) ??
      usableOnlineNodes.value[0]
    if (nextNode) {
      nodeId.value = nextNode.id
      applyMachineDefaults()
    }
  }
  if (!cosRuntime.value || !runtimeChoices.value.some((runtime) => runtime.id === cosRuntime.value)) {
    applyMachineDefaults()
  } else if (!cosModel.value && !cosModelTouched.value) {
    applyRuntimeDefaults(cosRuntime.value)
  }
  step.value = 2
  focusTitle()
}

async function startExistingCoS(): Promise<void> {
  const result = await cos.start()
  if (result.error) {
    lastStartError.value = result.error.trim() || '未知原因'
    setupError.value = `已创建但启动失败：${lastStartError.value}。可重试启动，或更换模型/机器后再试。`
    return
  }
  lastStartError.value = ''
  await completeOnboarding()
}

async function applyExistingChangesAndStart(): Promise<void> {
  const patch = buildExistingConfigPatch()
  if (Object.keys(patch).length > 0) {
    const saved = await cos.save(patch)
    if (saved.error) {
      setupError.value = `修改 CoS 配置失败：${saved.error}`
      return
    }
    if (saved.warning) ui.toast(saved.warning, 'info')
  }
  await startExistingCoS()
}

async function handleCosPrimary(): Promise<void> {
  if (busy.value) return
  setupError.value = ''
  if (nameError.value) {
    setupError.value = nameError.value
    return
  }
  if (cos.info) {
    if (cosStarted.value) {
      await completeOnboarding()
      return
    }
    cosBusy.value = true
    try {
      await applyExistingChangesAndStart()
    } finally {
      cosBusy.value = false
    }
    return
  }
  if (!hasUsableRuntime.value || !selectedNodeUsable.value || !cosRuntime.value) return
  cosBusy.value = true
  lastStartError.value = ''
  try {
    try {
      await apiCreateCoS(buildCoSInput())
    } catch (cause) {
      if (errorCode(cause) !== 'COS_EXISTS') {
        setupError.value = `创建 CoS 失败：${errorMessage(cause)}`
        return
      }
      // Another attempt (or a previous session) already created the singleton:
      // load it and continue start/complete, never issue a second create.
      const existing = await cos.load(true)
      if (!existing) {
        setupError.value = '创建 CoS 失败：已有 CoS，但未能读取它，请重试。'
        return
      }
      initializing.value = true
      applyExistingCoS(existing)
      initialNodeId.value = nodeId.value
      await nextTick()
      initializing.value = false
      if (cosStarted.value) {
        await completeOnboarding()
        return
      }
      await startExistingCoS()
      return
    }
    await cos.load(true)
    if (!cos.info) {
      setupError.value = 'CoS 已创建，但读取状态失败，请重试。'
      return
    }
    await startExistingCoS()
  } finally {
    cosBusy.value = false
  }
}

async function completeOnboarding(): Promise<void> {
  if (finishing.value) return
  finishing.value = true
  setupError.value = ''
  try {
    if (meta.meta?.onboardingCompleted !== true) {
      try {
        await patchSettings({ onboarding: { completed: true } })
      } catch (cause) {
        const code = errorCode(cause)
        if (code === 'COS_REQUIRED' || code === 'COS_NOT_CREATED') {
          setupError.value = '完成设置前必须先启动 CoS，请重试启动。'
        } else {
          setupError.value = `保存引导完成状态失败：${errorMessage(cause)}`
        }
        return
      }
    }
    await Promise.all([meta.load(true), cos.load(true)])
    if (meta.meta?.onboardingCompleted !== true) {
      setupError.value = meta.error
        ? `无法确认引导完成状态：${meta.error}`
        : '引导完成状态尚未生效，请重试。'
      return
    }
    clearProgress()
    ui.toast('设置完成，欢迎使用 Agent Groups')
    await nextTick()
    await router.replace('/rooms').catch(() => undefined)
  } finally {
    finishing.value = false
  }
}

/* -------------------------------------------------------------------------- */
/* Explainer carousels (step 1: Hub + Node, step 2: CoS + three layers)        */
/* -------------------------------------------------------------------------- */

const nodeSlides = [
  {
    kicker: 'Agent Groups',
    title: 'Agent Groups = Hub + Node',
    body: 'Hub 负责团队、房间、知识与设置；Node 是执行机器，负责运行 Runtime 和 Agent。',
  },
  {
    kicker: 'Hub',
    title: 'Hub 自动接入本机 Node',
    body: 'Hub 启动时会在这台机器上默认创建一个本机 Node，并检测它可用的 Runtime 和模型。',
  },
  {
    kicker: 'Node',
    title: '把其他设备接入为 Node',
    body: '在另一台设备上安装 Agent Groups 并执行加入命令，它就成为一个 Node，由 Hub 统一遥控。',
  },
]

const cosSlides = [
  {
    kicker: 'Chief of Stuffs',
    title: '什么是 Chief of Stuffs（CoS）',
    body: 'CoS 是 Chief of Staff，代表 Boss 协调团队：和 Boss 对齐目标、创建 issue 交给 Leader，并先处理团队发来的消息。',
  },
  {
    kicker: '三层结构',
    title: 'Boss → CoS → Leader / Niuma',
    body: 'Boss 给方向和验收；CoS 对齐目标并把目标拆成 issue；Leader 框定 issue，拆成 task 交给 Niuma 执行。',
    points: [
      'Boss：定方向、验收结果',
      'CoS：对齐目标、创建 issue、协调 Leader',
      'Leader / Niuma：框定 issue、拆解并完成任务',
    ],
  },
  {
    kicker: '创建之后',
    title: 'Hub 会启动 CoS',
    body: '创建完成后 Hub 会启动 CoS，并带你进入房间开始第一次对话。',
  },
]

const setupNextStep = computed(() => {
  if (step.value === 1) {
    if (hasUsableRuntime.value) return '下一步：选择 Runtime 与模型，创建 Chief of Stuffs。'
    if (!localNode.value) return '下一步：确认 Hub 正在运行，等待本机 Node 接入。'
    if (!localNodeOnline.value) return '下一步：启动本机 Node 后刷新检测。'
    return '下一步：安装并登录任一 Runtime 后刷新检测。'
  }
  if (!cos.info) {
    if (!hasUsableRuntime.value) return '下一步：先准备可用的 Runtime，再创建 CoS。'
    if (!selectedNodeUsable.value || !activeCosRuntime.value) return '下一步：选择可用的 Node 与 Runtime。'
    if (nameError.value) return '下一步：修正名字后创建 CoS。'
    return `下一步：点击「${cosPrimaryLabel.value}」，完成后进入房间。`
  }
  if (cosStarted.value) return `下一步：点击「${cosPrimaryLabel.value}」。`
  if (cosStatusRaw.value === 'starting') return '下一步：CoS 正在启动，请稍候…'
  return `下一步：点击「${cosPrimaryLabel.value}」，完成后进入房间。`
})

/* -------------------------------------------------------------------------- */
/* Watchers / lifecycle                                                        */
/* -------------------------------------------------------------------------- */

watch(
  () => [nodeId.value, runtimeChoices.value.map((runtime) => `${runtime.id}:${runtime.state}`).join(',')] as const,
  (next, previous) => {
    if (initializing.value || !previous) return
    if (next[0] !== previous[0]) applyMachineDefaults()
    else if (next[1] !== previous[1]) ensureRuntimeAvailable()
  },
)

watch(cosRuntime, (next, previous) => {
  if (initializing.value || next === previous) return
  applyRuntimeDefaults(next)
})

watch(
  [step, nodeId, cosRuntime, cosModel, cosName],
  () => {
    if (!initialized.value || initializing.value) return
    persistProgress()
  },
  { deep: true },
)

async function init(): Promise<void> {
  initializing.value = true
  setupError.value = ''
  await Promise.all([meta.load(true), loadNodes(), cos.load(true)])
  const existing = cos.info
  const chosenNode = defaultNodeForSetup(existing)
  nodeId.value = chosenNode?.id ?? ''
  initialNodeId.value = nodeId.value

  if (existing) {
    applyExistingCoS(existing)
    step.value = 2
  } else {
    cosName.value = savedProgress?.name?.trim() ? savedProgress.name : DEFAULT_COS_NAME
    const choices = runtimeChoices.value
    const savedRuntime =
      savedProgress?.runtime && choices.some((runtime) => runtime.id === savedProgress.runtime && runtime.state === 'ready')
        ? savedProgress.runtime
        : ''
    const chosenRuntime =
      savedRuntime || choices.find((runtime) => runtime.state === 'ready')?.id || choices[0]?.id || ''
    cosRuntime.value = chosenRuntime
    if (savedRuntime && savedProgress?.model !== undefined) {
      cosModel.value = savedProgress.model
      cosProvider.value = runtimeDefaults(chosenRuntime).provider
      cosModelTouched.value = savedProgress.model.trim().length > 0
    } else {
      applyRuntimeDefaults(chosenRuntime)
    }
    const canResumeStep2 =
      savedProgress?.step === 2 && selectedNodeUsable.value && Boolean(cosRuntime.value)
    step.value = canResumeStep2 ? 2 : 1
  }

  await nextTick()
  initializing.value = false
  initialized.value = true
  persistProgress()
  focusTitle()
  if (existing && cosStarted.value) await completeOnboarding()
}

onMounted(() => {
  void init()
})

onBeforeUnmount(() => {
  if (copyTimer !== undefined) window.clearTimeout(copyTimer)
  stopJoinPoll()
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
        class="icon-btn ob-refresh"
        type="button"
        data-testid="setup-refresh"
        title="刷新节点、Runtime 与模型"
        aria-label="刷新节点、Runtime 与模型"
        :aria-busy="rechecking ? 'true' : undefined"
        :disabled="rechecking || busy"
        @click="recheckRuntimes"
      >
        <Icon name="refresh" :class="{ 'ob-refresh-icon--spin': rechecking }" />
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
        <section class="ob-shell">
          <main class="ob-main">
            <!-- Step 1: 接入 Node -->
            <template v-if="step === 1">
              <h1 ref="titleEl" tabindex="-1" class="ob-title compact">接入 Node</h1>
              <p class="ob-body">
                Agent Groups 由 Hub 和 Node 组成：Hub 管团队、房间和设置，Node 是执行机器。
                Hub 已默认接入本机 Node，也可以把其他设备接入为 Node，由 Hub 遥控。
              </p>
              <div class="ob-step-content" data-testid="setup-node-step">
                <InfoCarousel
                  test-id="setup-node-carousel"
                  aria-label="Hub 与 Node 说明"
                  :slides="nodeSlides"
                />

                <div class="ob-node-layout">
                  <aside class="ob-hub-card" data-testid="setup-hub-info">
                    <span class="kicker">Hub</span>
                    <h2 class="ob-card-title">Hub</h2>
                    <p class="ob-setup-meta">团队、房间、知识与设置都在这里。</p>
                    <dl class="ob-fact-list">
                      <div class="ob-fact-row">
                        <dt>版本</dt>
                        <dd class="mono" data-testid="setup-hub-version">{{ meta.version || '—' }}</dd>
                      </div>
                      <div class="ob-fact-row">
                        <dt>数据目录</dt>
                        <dd class="mono" data-testid="setup-hub-data-dir">{{ meta.dataDir || '—' }}</dd>
                      </div>
                      <div class="ob-fact-row">
                        <dt>访问地址</dt>
                        <dd class="mono" data-testid="setup-hub-url">{{ hubURL }}</dd>
                      </div>
                      <div v-if="meta.meta?.apiVersion" class="ob-fact-row">
                        <dt>API</dt>
                        <dd class="mono">{{ meta.meta.apiVersion }}</dd>
                      </div>
                    </dl>
                  </aside>

                  <div class="ob-node-column">
                    <div class="ob-node-list" data-testid="setup-node-list">
                      <div
                        v-for="node in activeNodes"
                        :key="node.id"
                        class="ob-node-card"
                        :class="{ 'is-local': nodeIsLocal(node) }"
                        :data-testid="nodeIsLocal(node) ? 'setup-local-node' : 'setup-node-card'"
                        :data-node-id="node.id"
                        :data-node-status="node.status"
                      >
                        <div class="ob-node-head">
                          <div class="ob-node-identity">
                            <span class="ob-node-mark" aria-hidden="true">{{ nodeInitial(node) }}</span>
                            <div class="ob-node-text">
                              <span class="kicker">{{ nodeIsLocal(node) ? '本机 Node' : 'Node' }} · 由 Hub 接入</span>
                              <div v-if="renamingId === node.id" class="ob-node-rename">
                                <TextInput
                                  v-model="renameValue"
                                  data-testid="setup-node-rename-input"
                                  :maxlength="NAME_MAX_LEN"
                                  autocomplete="off"
                                  aria-label="Node 名称"
                                  :disabled="renameSaving"
                                />
                                <Button
                                  size="sm"
                                  variant="solid"
                                  data-testid="setup-node-rename-save"
                                  :loading="renameSaving"
                                  @click="saveNodeRename(node)"
                                >
                                  保存
                                </Button>
                                <Button
                                  size="sm"
                                  variant="quiet"
                                  data-testid="setup-node-rename-cancel"
                                  :disabled="renameSaving"
                                  @click="cancelNodeRename"
                                >
                                  取消
                                </Button>
                              </div>
                              <div v-else class="ob-node-name-row">
                                <b
                                  :data-testid="nodeIsLocal(node) ? 'setup-local-node-name' : 'setup-node-name'"
                                >{{ nodeDisplayName(node) }}</b>
                                <button
                                  class="ob-link-toggle ob-node-rename-btn"
                                  type="button"
                                  data-testid="setup-node-rename"
                                  @click="startNodeRename(node)"
                                >
                                  重命名
                                </button>
                              </div>
                              <span class="mono ob-node-sub">
                                {{ node.platform || '—' }}{{ node.arch ? ` · ${node.arch}` : '' }} · Node {{ node.version || '—' }}
                              </span>
                            </div>
                          </div>
                          <span class="tag" :class="{ 'tag-off': node.status !== 'online' }">
                            {{ machineStatusLabel(node.status) }}
                          </span>
                        </div>
                        <p
                          v-if="renamingId === node.id && renameError"
                          class="ob-setup-warn"
                          role="alert"
                          data-testid="setup-node-rename-error"
                        >
                          {{ renameError }}
                        </p>

                        <div
                          v-if="runtimeOverviewByNode.get(node.id)?.length"
                          class="runtime-table ob-node-runtimes"
                          data-testid="setup-runtime-overview"
                        >
                          <div
                            v-for="runtime in runtimeOverviewByNode.get(node.id) ?? []"
                            :key="runtime.id"
                            class="runtime-row"
                            data-testid="setup-runtime-row"
                            :data-runtime-id="runtime.id"
                            :data-runtime-state="runtime.state"
                          >
                            <div class="ob-runtime-main">
                              <b>{{ runtime.name }}</b>
                              <span>{{ runtime.version || runtime.hint || '—' }}</span>
                            </div>
                            <span class="ob-runtime-right">
                              <span data-testid="setup-runtime-model-count">{{ runtime.modelCount }} 个模型</span>
                              <span class="tag" :class="{ 'tag-off': runtime.state !== 'ready' }">
                                {{ runtimeStateLabel(runtime.state) }}
                              </span>
                            </span>
                          </div>
                        </div>
                        <p v-else class="ob-setup-meta">该 Node 暂未上报 Runtime。</p>
                      </div>

                      <p v-if="!activeNodes.length" class="ob-setup-meta" data-testid="setup-no-node">
                        还没有检测到 Node，等待 Hub 接入本机。
                      </p>
                    </div>

                    <template v-if="!hasUsableRuntime">
                      <p class="ob-setup-warn" data-testid="setup-no-runtime" role="status">
                        {{ noRuntimeMessage }}
                      </p>
                      <ul v-if="installHints.length" class="ob-install-hints" data-testid="setup-install-hints">
                        <li v-for="hint in installHints" :key="hint">{{ hint }}</li>
                      </ul>
                    </template>

                    <button
                      class="ob-add-node"
                      type="button"
                      data-testid="setup-add-node"
                      :aria-expanded="joinOpen"
                      @click="toggleJoinPanel"
                    >
                      {{ joinOpen ? '收起接入说明' : '＋ 接入更多 node' }}
                    </button>

                    <div v-if="joinOpen" class="ob-join" data-testid="setup-join-panel">
                      <ol class="ob-join-steps">
                        <li>
                          <b>1. 如何安装</b>
                          <p class="ob-setup-meta">
                            在目标设备上安装与 Hub 相同版本的 Agent Groups（<code>ag</code>），并确认设备上已安装可用的 Runtime。
                            没有现成安装包时，可用仓库的 <code>scripts/install-node.sh</code> 一次装好 <code>ag</code>、服务和 PATH（macOS launchd / Linux systemd 用户级，见 runbook §9）。
                          </p>
                        </li>
                        <li>
                          <b>2. 输入接入命令</b>
                          <p class="ob-setup-meta">
                            先执行下面的加入命令（<code>&lt;node-name&gt;</code> 换成节点名），再执行
                            <code>ag node run</code> 启动 Node。
                          </p>
                          <p v-if="joinError" class="ob-setup-warn" role="alert" data-testid="setup-join-error">
                            {{ joinError }}
                          </p>
                          <div class="ob-join-actions">
                            <Button
                              variant="outline"
                              size="sm"
                              data-testid="setup-join-generate"
                              :disabled="joinLoading"
                              :loading="joinLoading"
                              @click="generateJoinToken"
                            >
                              {{ joinToken ? '重新生成加入 token' : '生成加入 token' }}
                            </Button>
                          </div>
                          <template v-if="joinToken">
                            <p class="ob-setup-meta" data-testid="setup-join-expiry">
                              Token 仅显示一次{{ joinToken.expiresAt ? `，有效期至 ${joinToken.expiresAt}` : '' }}。
                            </p>
                            <code class="ob-join-code mono" data-testid="setup-join-command">{{ joinCommand }}</code>
                            <div class="ob-join-actions">
                              <Button size="sm" data-testid="setup-join-copy-command" @click="copyJoinCommand">
                                {{ copyState === 'command' ? '已复制' : '复制命令' }}
                              </Button>
                              <Button
                                variant="outline"
                                size="sm"
                                data-testid="setup-join-copy-token"
                                @click="copyJoinToken"
                              >
                                {{ copyState === 'token' ? '已复制' : '复制 token' }}
                              </Button>
                            </div>
                          </template>
                        </li>
                      </ol>
                    </div>

                    <div class="ob-recheck-row">
                      <Button
                        variant="outline"
                        size="sm"
                        data-testid="setup-recheck"
                        :disabled="rechecking || busy"
                        :loading="rechecking"
                        @click="recheckRuntimes"
                      >
                        {{ rechecking ? '检测中…' : '重新检测' }}
                      </Button>
                      <span class="ob-setup-meta">安装并登录 Runtime 后点这里，不需要重新开始。</span>
                    </div>
                    <p v-if="nodeError" class="ob-setup-warn" data-testid="setup-node-error">{{ nodeError }}</p>
                  </div>
                </div>
              </div>
            </template>

            <!-- Step 2: 创建 Chief of Stuffs -->
            <template v-else>
              <h1 ref="titleEl" tabindex="-1" class="ob-title compact">创建 Chief of Stuffs</h1>
              <p class="ob-body">
                选择 Node、Runtime、模型和名字。创建后 Hub 会启动 CoS，并带你进入主界面。
              </p>
              <div class="ob-step-content" data-testid="setup-cos-step">
                <InfoCarousel
                  test-id="setup-cos-carousel"
                  aria-label="Chief of Stuffs 说明"
                  :slides="cosSlides"
                />

                <div
                  v-if="cos.info"
                  class="ob-cos-status"
                  :class="{ 'is-ready': cosStarted, 'is-failed': !cosStarted && Boolean(cosFailureReason) }"
                  data-testid="setup-cos-status"
                >
                  <div class="ob-setup-head">
                    <span class="ob-done-title">
                      <span v-if="cosStarted" class="ob-done-check" aria-hidden="true">✓</span>
                      {{ cosStatusTitle }}
                    </span>
                    <span class="tag" :class="{ 'tag-off': !cosStarted }">{{ cosStatusLabel }}</span>
                  </div>
                  <p class="ob-done-line">{{ cosStatusDetail }}</p>
                  <p
                    v-if="cosFailureReason"
                    class="ob-setup-warn"
                    data-testid="setup-cos-status-error"
                    role="alert"
                  >
                    {{ cosFailureReason }}
                  </p>
                </div>

                <div class="ob-setup-block">
                  <div class="ob-cos-form" data-testid="setup-cos-form" data-columns="3">
                    <div class="ob-cos-col">
                      <label class="field ob-cos-name-field">
                        <span class="field-label">名字</span>
                        <TextInput
                          v-model="cosName"
                          data-testid="setup-cos-name"
                          :maxlength="NAME_MAX_LEN"
                          placeholder="Old Humpy"
                          autocomplete="off"
                          :disabled="busy"
                        />
                        <span v-if="nameError" class="ob-setup-warn" role="alert" data-testid="setup-cos-name-error">
                          {{ nameError }}
                        </span>
                      </label>
                      <label class="field">
                        <span class="field-label">Node</span>
                        <SelectInput
                          v-model="nodeId"
                          data-testid="setup-cos-machine"
                          :disabled="busy || !nodes.length"
                        >
                          <option v-if="!nodes.length" value="">没有执行节点</option>
                          <option
                            v-for="node in nodes"
                            :key="node.id"
                            :value="node.id"
                            :disabled="!isSelectableNode(node)"
                          >
                            {{ machineOptionLabel(node) }}
                          </option>
                        </SelectInput>
                      </label>
                    </div>

                    <label class="field">
                      <span class="field-label">Runtime</span>
                      <SelectInput
                        v-model="cosRuntime"
                        data-testid="setup-cos-runtime"
                        :disabled="busy || !runtimeSelectOptions.length"
                      >
                        <option v-if="!runtimeSelectOptions.length" value="">没有可用的 Runtime</option>
                        <option
                          v-for="runtime in runtimeSelectOptions"
                          :key="runtime.id"
                          :value="runtime.id"
                          :disabled="runtime.state !== 'ready'"
                        >
                          {{ runtimeOptionLabel(runtime) }}
                        </option>
                      </SelectInput>
                      <span
                        v-if="selectedNode && !runtimeChoices.length && !cos.info"
                        class="ob-setup-warn"
                        data-testid="setup-cos-no-runtime"
                      >
                        所选 Node 没有上报任何 Runtime，请换一个 Node 或重新检测。
                      </span>
                    </label>

                    <label class="field" data-testid="setup-cos-model-field">
                      <span class="field-label">模型</span>
                      <ModelPicker
                        v-if="cosModelOptions.length"
                        input-label="搜索 CoS 模型"
                        v-model="cosModel"
                        :options="cosModelOptions"
                        :source="cosModelSource"
                        :error="cosModelError"
                        :hint="cosModelHint"
                        :loading="busy"
                        :retrying="modelsRetrying"
                        :reset-key="`${selectedNode?.id ?? ''}|${activeCosRuntime?.id ?? ''}`"
                        @update:model-value="cosModelTouched = true"
                        @retry="retryModels"
                      />
                      <template v-else>
                        <p
                          v-if="cosModelError"
                          class="ob-setup-warn"
                          role="alert"
                          data-testid="setup-cos-model-error"
                        >
                          {{ cosModelError }}
                        </p>
                        <button
                          v-if="cosModelError"
                          class="btn btn-quiet btn-sm"
                          type="button"
                          data-testid="setup-cos-model-retry"
                          :disabled="modelsRetrying"
                          @click="retryModels"
                        >
                          {{ modelsRetrying ? '重试中…' : '重试获取模型列表' }}
                        </button>
                        <TextInput
                          v-model="cosModel"
                          data-testid="setup-cos-model"
                          autocomplete="off"
                          :placeholder="cosModelPlaceholder"
                          :disabled="busy"
                          @input="cosModelTouched = true"
                        />
                        <span
                          v-if="cosModelHint"
                          class="ob-setup-meta"
                          data-testid="setup-cos-model-hint"
                        >
                          {{ cosModelHint }}
                        </span>
                      </template>
                    </label>
                  </div>

                  <p v-if="selectedNode && !selectedNodeUsable" class="ob-setup-warn" data-testid="setup-cos-node-warning">
                    所选 Node 当前不在线或没有可用 Runtime；可换一个 Node，或重新检测后再试。
                  </p>

                  <p v-if="cosModelOptions.length && cosModelHint" class="ob-setup-meta">
                    {{ cosModelHint }}
                  </p>
                  <p v-if="cosRuntime === 'dsh' && dshDefaultsHint" class="ob-setup-meta ob-dsh-hint">
                    {{ dshDefaultsHint }}
                  </p>

                  <p
                    v-if="!hasUsableRuntime && !cos.info"
                    class="ob-setup-warn"
                    data-testid="setup-cos-no-usable-runtime"
                  >
                    没有可用的 Runtime，请先安装并登录 Runtime 后重新检测。
                    <button
                      class="btn btn-quiet btn-sm ob-recheck"
                      type="button"
                      data-testid="setup-cos-recheck"
                      :disabled="rechecking"
                      @click="recheckRuntimes"
                    >
                      {{ rechecking ? '检测中…' : '重新检测' }}
                    </button>
                  </p>
                  <p v-if="cos.info && !cosStarted" class="ob-setup-meta">
                    如果改了模型或 Node，会先保存到 CoS 配置再启动；只改名字也会一并保存。
                  </p>
                </div>
              </div>
            </template>
          </main>
        </section>
      </div>
    </div>

    <footer class="ob-foot">
      <div class="ob-foot-actions">
        <span class="ob-next-hint" data-testid="setup-next-hint">{{ setupNextStep }}</span>
        <Button
          v-if="step === 2 && !cos.info"
          variant="outline"
          data-testid="setup-prev"
          :disabled="busy"
          @click="goPrev"
        >
          上一步
        </Button>
        <Button
          v-if="step === 1"
          variant="solid"
          data-testid="setup-next"
          :disabled="!hasUsableRuntime || busy || rechecking"
          @click="nextStep"
        >
          下一步
        </Button>
        <Button
          v-else
          variant="solid"
          data-testid="setup-cos-create"
          :disabled="cosPrimaryDisabled"
          :loading="busy"
          @click="handleCosPrimary"
        >
          {{ cosPrimaryLabel }}
        </Button>
      </div>
    </footer>
  </div>
</template>

<style scoped>
.onboard {
  height: 100vh;
  height: 100dvh;
}

.ob-main {
  min-width: 0;
  width: 100%;
}

.ob-scroll {
  min-height: 0;
  align-items: flex-start;
}

.ob-wrap {
  width: 100%;
  margin: auto 0;
}

/* One-column shell: the old status plate aside is gone; content uses the
   full width with Hub info + Node list side by side on step 1. */
.ob-shell {
  display: block;
  padding: var(--space-8) var(--space-7) var(--space-10);
}

.ob-step-content {
  display: grid;
  gap: var(--space-4);
  margin-top: var(--space-3-5);
}

.setup-error-bar {
  width: min(1180px, calc(100% - var(--space-7)));
  margin: var(--space-3) auto 0;
  padding: var(--space-2) var(--space-3);
  border: 1px solid var(--red);
  background: var(--red-soft);
  color: var(--red);
  font-size: var(--font-size-sm);
  line-height: var(--line-height-relaxed);
  border-radius: var(--radius-md);
}

.ob-title:focus {
  outline: none;
}

.ob-setup {
  display: grid;
  gap: var(--space-4);
  margin-top: var(--space-4-5);
}

.ob-setup-block {
  display: grid;
  gap: var(--space-3);
}

.ob-setup-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.ob-setup-meta {
  display: block;
  margin: 0;
  font-size: var(--font-size-10-5);
  line-height: var(--line-height-relaxed);
  color: var(--muted);
}

.ob-setup-meta code,
.ob-join-steps code {
  font-family: var(--mono);
  font-size: var(--font-size-9-5);
  padding: 0 var(--space-0-75);
  border-radius: var(--radius-xs);
  background: var(--sheet-2);
  color: var(--ink-2);
}

.ob-dsh-hint {
  margin-top: var(--space-1);
}

/* Step 1 · Hub info column + Node list column */
.ob-node-layout {
  display: grid;
  grid-template-columns: minmax(220px, 0.72fr) minmax(0, 1.9fr);
  gap: var(--space-4-5);
  align-items: start;
}

.ob-hub-card {
  display: grid;
  gap: var(--space-1-5);
  padding: var(--space-3-5) var(--space-4);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  min-width: 0;
}

.ob-card-title {
  margin: 0;
  font-family: var(--serif);
  font-size: var(--font-size-20);
  font-weight: var(--font-weight-medium);
  line-height: var(--line-height-1-25);
}

.ob-fact-list {
  display: grid;
  gap: var(--space-1-5);
  margin: var(--space-1-5) 0 0;
  padding-top: var(--space-2-5);
  border-top: 1px solid var(--hair);
}

.ob-fact-row {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  align-items: baseline;
  gap: var(--space-2-5);
  font-size: var(--font-size-10-5);
  line-height: var(--line-height-1-55);
}

.ob-fact-row dt {
  color: var(--muted);
  white-space: nowrap;
}

.ob-fact-row dd {
  margin: 0;
  color: var(--ink-2);
  text-align: right;
  overflow-wrap: anywhere;
}

.ob-node-column {
  display: grid;
  gap: var(--space-3);
  min-width: 0;
}

.ob-node-list {
  display: grid;
  gap: var(--space-2-5);
}

.ob-node-card {
  display: grid;
  gap: var(--space-2);
  padding: var(--space-2-75) var(--space-3-5);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  min-width: 0;
}

.ob-node-card.is-local {
  border-color: var(--hair-strong);
}

.ob-node-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-3);
}

.ob-node-identity {
  display: flex;
  align-items: center;
  gap: var(--space-2-5);
  min-width: 0;
  flex: 1;
}

.ob-node-text {
  display: grid;
  gap: var(--space-0-5);
  min-width: 0;
  flex: 1;
}

.ob-node-text .kicker {
  font-size: var(--font-size-2xs);
  letter-spacing: .08em;
  color: var(--muted);
}

.ob-node-name-row {
  display: flex;
  align-items: baseline;
  gap: var(--space-2);
  min-width: 0;
  flex-wrap: wrap;
}

.ob-node-name-row b {
  font-family: var(--serif);
  font-size: var(--font-size-18);
  font-weight: var(--font-weight-medium);
  line-height: var(--line-height-1-25);
  overflow-wrap: anywhere;
}

.ob-node-rename-btn {
  font-size: var(--font-size-10-5);
}

.ob-node-rename {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  flex-wrap: wrap;
}

.ob-node-rename .input {
  max-width: 240px;
  height: 30px;
  padding: 0 var(--space-2);
  font-size: var(--font-size-md);
}

.ob-node-mark {
  width: 34px;
  height: 34px;
  flex: 0 0 34px;
  display: grid;
  place-items: center;
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-lg);
  background: var(--sheet-2);
  color: var(--copper);
  font-family: var(--mono);
  font-size: var(--font-size-md);
}

.ob-node-sub {
  font-size: var(--font-size-9-5);
  color: var(--muted);
  overflow-wrap: anywhere;
}

.ob-node-runtimes {
  margin: 0;
  border-top: 1px solid var(--hair);
}

.ob-node-runtimes .runtime-row:last-child {
  border-bottom: 0;
  padding-bottom: 0;
}

.ob-add-node {
  justify-self: start;
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding: var(--space-1-5) var(--space-2-5);
  border: 1px dashed var(--hair-strong);
  border-radius: var(--radius-md);
  background: var(--sheet-2);
  color: var(--copper-ink);
  font: inherit;
  font-size: var(--font-size-11-5);
  cursor: pointer;
}

.ob-add-node:hover {
  border-color: var(--copper);
  color: var(--copper);
}

.ob-add-node:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 2px;
}

.ob-runtime-main {
  min-width: 0;
  flex-wrap: wrap;
  row-gap: var(--space-0-5);
}

.ob-runtime-right {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  flex: 0 0 auto;
  white-space: nowrap;
}

.ob-install-hints {
  margin: 0;
  padding-left: var(--space-4);
  display: grid;
  gap: var(--space-1);
  font-size: var(--font-size-sm);
  line-height: var(--line-height-1-65);
  color: var(--ink-2);
}

.ob-recheck-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.ob-link-toggle {
  justify-self: start;
  padding: 0;
  border: 0;
  background: none;
  color: var(--copper-ink);
  font: inherit;
  font-size: var(--font-size-11-5);
  cursor: pointer;
  text-decoration: underline;
  text-underline-offset: 3px;
}

.ob-link-toggle:hover {
  color: var(--ink);
}

.ob-link-toggle:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 2px;
  border-radius: var(--radius-xs);
}

.ob-join {
  display: grid;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-3-5);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet-2);
}

.ob-join-steps {
  display: grid;
  gap: var(--space-3);
  margin: 0;
  padding: 0;
  list-style: none;
  counter-reset: none;
}

.ob-join-steps > li {
  display: grid;
  gap: var(--space-1-5);
}

.ob-join-steps > li > b {
  font-size: var(--font-size-md);
  font-weight: var(--font-weight-medium);
  color: var(--ink);
}

.ob-join-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.ob-join-code {
  display: block;
  padding: var(--space-2) var(--space-2-5);
  border: 1px solid var(--hair);
  border-radius: var(--radius-sm);
  background: var(--sheet);
  color: var(--ink-2);
  font-size: var(--font-size-xs);
  line-height: var(--line-height-1-65);
  overflow-wrap: anywhere;
  user-select: text;
}

/* Step 2 · three-column form: [name + Node] [Runtime] [model] */
.ob-cos-form {
  display: grid;
  grid-template-columns: minmax(240px, 1.15fr) minmax(0, 1fr) minmax(0, 1.15fr);
  gap: var(--space-4);
  align-items: start;
}

.ob-cos-col {
  display: grid;
  gap: var(--space-4);
  min-width: 0;
}

.ob-cos-form > .field {
  min-width: 0;
}

.ob-cos-status {
  display: grid;
  gap: var(--space-1-5);
  padding: var(--space-3);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
}

.ob-cos-status.is-ready {
  border-color: var(--green);
}

.ob-cos-status.is-failed {
  border-color: var(--amber);
}

.ob-done-title {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-5);
  font-family: var(--serif);
  font-size: var(--font-size-17);
  font-weight: var(--font-weight-medium);
  color: var(--ink);
}

.ob-done-check {
  display: inline-grid;
  place-items: center;
  width: 18px;
  height: 18px;
  border-radius: var(--radius-circle);
  border: 1px solid var(--copper);
  color: var(--copper);
  font-size: var(--font-size-sm);
  line-height: var(--line-height-1);
}

.ob-done-line {
  margin: 0;
  font-size: var(--font-size-md);
  line-height: var(--line-height-1-65);
  color: var(--ink-2);
  overflow-wrap: anywhere;
}

.ob-cos-setup .ob-leader-grid {
  margin-top: var(--space-1);
}

/* Footer: next-step hint sits right next to the primary action, never alone. */
.ob-foot {
  justify-content: flex-end;
  gap: var(--space-3);
}

.ob-foot-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: var(--space-2-5);
  flex: 1;
  min-width: 0;
}

.ob-next-hint {
  font-size: var(--font-size-sm);
  line-height: var(--line-height-base);
  color: var(--muted);
  text-align: right;
  max-width: 560px;
}

.ob-refresh {
  flex: 0 0 auto;
}

.ob-refresh:disabled {
  opacity: .5;
  cursor: not-allowed;
}

.ob-refresh-icon--spin {
  animation: ob-refresh-spin .7s linear infinite;
}

@keyframes ob-refresh-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 960px) {
  .ob-node-layout,
  .ob-cos-form {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 720px) {
  .ob-shell {
    padding: var(--space-5) var(--space-4) var(--space-8);
  }

  .setup-error-bar {
    width: calc(100% - var(--space-8));
    margin-top: var(--space-2);
  }

  .ob-foot {
    height: auto;
    padding: var(--space-2-5) var(--space-4);
  }

  .ob-foot-actions {
    flex-wrap: wrap;
  }

  .ob-next-hint {
    flex: 1 1 100%;
    max-width: none;
    text-align: left;
  }

  .ob-node-head {
    align-items: flex-start;
  }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .ob-setup-meta,
  .ob-setup-meta code,
  .ob-join-steps code,
  .ob-fact-row,
  .ob-node-rename-btn,
  .ob-node-sub {
    font-size: 11px;
  }
}

/* #125 A-15: the data-dir path used to break mid-token beside its label. On
   phones put the label above the value so the path wraps on its own full line. */
@media (max-width: 720px) {
  .ob-fact-row { grid-template-columns: minmax(0, 1fr); gap: 0; }
  .ob-fact-row dd { text-align: left; }
}
</style>
