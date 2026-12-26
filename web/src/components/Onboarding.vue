<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ApiError, errorMessage } from '../api/client'
import { runtimeDisplayName, normalizeRuntimeId } from '../api/meta'
import {
  issueNodeJoinToken,
  listNodes,
  refreshNodeModels,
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
import Icon from './Icon.vue'
import ModelPicker from './ui/ModelPicker.vue'
import SelectInput from './ui/SelectInput.vue'
import TextInput from './ui/TextInput.vue'

/**
 * Two-step first-run setup (PRD 4.6 ①):
 *
 *   1 / 2  machine / runtime detection (auto local node; optional join command)
 *   2 / 2  choose machine + runtime + model + name, create and start the CoS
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

function readProgress(): SavedSetupProgress | null {
  try {
    const raw = sessionStorage.getItem(PROGRESS_KEY)
    if (!raw) return null
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return null
    return parsed as SavedSetupProgress
  } catch {
    return null
  }
}

function persistProgress(): void {
  try {
    sessionStorage.setItem(
      PROGRESS_KEY,
      JSON.stringify({
        step: step.value,
        nodeId: nodeId.value,
        runtime: cosRuntime.value,
        model: cosModel.value,
        name: cosName.value,
      }),
    )
  } catch {
    // sessionStorage unavailable: setup still works without resume-on-refresh.
  }
}

function clearProgress(): void {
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
const localNodeLabel = computed(() => machineLabel(localNode.value))
const localNodeInitial = computed(() => (localNode.value?.name || '本').charAt(0))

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
const localReadyRuntimes = computed(() =>
  localRuntimeOverview.value.filter((item) => item.usable && item.state === 'ready'),
)

const localSummary = computed(() => {
  const node = localNode.value
  if (!node) return '这台 Mac：还没有检测到执行节点。'
  if (!localNodeOnline.value) return `${localNodeLabel.value}：离线，等待本机节点重新接入。`
  if (!localReadyRuntimes.value.length) return `${localNodeLabel.value}：已在线，但没有可用 Runtime。`
  return `${localNodeLabel.value}：${localReadyRuntimes.value
    .map((item) => `${item.name} 可用，${item.modelCount} 个模型`)
    .join('；')}`
})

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

async function toggleJoinPanel(): Promise<void> {
  joinOpen.value = !joinOpen.value
  if (joinOpen.value && !joinToken.value) await generateJoinToken()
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
/* Right-hand summary plate (status only; details stay in the main column)     */
/* -------------------------------------------------------------------------- */

const setupSummaryStatus = computed(() => {
  if (step.value === 1) return localReadyRuntimes.value.length ? '已就绪' : '待检测'
  if (!cos.info) return '待创建'
  return cosStarted.value ? '已启动' : cosStatusLabel.value
})

interface SetupSummaryCheck {
  key: 'node' | 'runtime' | 'config'
  label: string
  state: 'ok' | 'pending'
  stateLabel: string
}

const setupSummaryChecks = computed<SetupSummaryCheck[]>(() => {
  if (step.value === 1) {
    const node = localNode.value
    const nodeReady = Boolean(node && localNodeOnline.value)
    const runtimeReady = localReadyRuntimes.value.length > 0
    return [
      {
        key: 'node',
        label: '本机接入',
        state: nodeReady ? 'ok' : 'pending',
        stateLabel: nodeReady ? '已接入' : node ? '未在线' : '等待接入',
      },
      {
        key: 'runtime',
        label: '可用 Runtime',
        state: runtimeReady ? 'ok' : 'pending',
        stateLabel: runtimeReady ? '可用' : '暂无',
      },
    ]
  }
  const configReady = nameError.value
    ? false
    : cos.info
      ? true
      : selectedNodeUsable.value && activeCosRuntime.value?.state === 'ready'
  return [
    {
      key: 'config',
      label: '配置',
      state: configReady ? 'ok' : 'pending',
      stateLabel: configReady ? '已就绪' : '待完善',
    },
  ]
})

const setupNextStep = computed(() => {
  if (step.value === 1) {
    if (hasUsableRuntime.value) return '下一步：选择 Runtime 与模型，创建你的 CoS。'
    if (!localNode.value) return '下一步：确认 Hub 正在运行，等待本机节点接入。'
    if (!localNodeOnline.value) return '下一步：启动本机节点后刷新检测。'
    return '下一步：安装并登录任一 Runtime 后刷新检测。'
  }
  if (!cos.info) {
    if (!hasUsableRuntime.value) return '下一步：先准备可用的 Runtime，再创建 CoS。'
    if (!selectedNodeUsable.value || !activeCosRuntime.value) return '下一步：选择可用的机器与 Runtime。'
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
            <!-- Step 1: machine / runtime -->
            <template v-if="step === 1">
              <h1 ref="titleEl" tabindex="-1" class="ob-title compact">接入这台机器<br />开始两步设置</h1>
              <p class="ob-body">
                Hub 会自动接入本机并检测可用的 Runtime 和模型。有可用的 Runtime 后就能创建 CoS、开始聊天。
              </p>
              <div class="ob-setup" data-testid="setup-node-step">
                <div class="ob-setup-block">
                  <div class="ob-node-card" data-testid="setup-local-node">
                    <div class="ob-node-identity">
                      <span class="ob-node-mark" aria-hidden="true">{{ localNodeInitial }}</span>
                      <div>
                        <span class="kicker">本机 · 自动接入</span>
                        <b data-testid="setup-local-node-name">{{ localNodeLabel }}</b>
                        <span class="mono ob-node-sub">
                          {{
                            localNode
                              ? `${localNode.name} · ${localNode.platform || '—'}${localNode.arch ? ` · ${localNode.arch}` : ''}`
                              : '等待 Hub 自动接入本机节点'
                          }}
                        </span>
                      </div>
                    </div>
                    <span class="tag" :class="{ 'tag-off': !localNodeOnline }">
                      {{ localNode ? machineStatusLabel(localNode.status) : '未接入' }}
                    </span>
                  </div>

                  <p class="ob-summary-line" data-testid="setup-local-summary">{{ localSummary }}</p>

                  <div
                    v-if="localRuntimeOverview.length"
                    class="runtime-table"
                    data-testid="setup-runtime-overview"
                  >
                    <div
                      v-for="runtime in localRuntimeOverview"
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

                  <template v-if="!hasUsableRuntime">
                    <p class="ob-setup-warn" data-testid="setup-no-runtime" role="status">
                      {{ noRuntimeMessage }}
                    </p>
                    <ul v-if="installHints.length" class="ob-install-hints" data-testid="setup-install-hints">
                      <li v-for="hint in installHints" :key="hint">{{ hint }}</li>
                    </ul>
                  </template>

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

                <div class="ob-setup-block ob-other-machine">
                  <button
                    class="ob-link-toggle"
                    type="button"
                    data-testid="setup-other-machine"
                    :aria-expanded="joinOpen"
                    @click="toggleJoinPanel"
                  >
                    {{ joinOpen ? '收起「用别的机器」' : '用别的机器' }}
                  </button>
                  <p class="ob-setup-meta">
                    可选：在另一台机器上运行一条加入命令，把它接入为执行节点。本机已可用时可以继续。
                  </p>
                  <div v-if="joinOpen" class="ob-join" data-testid="setup-join-panel">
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
                  </div>
                </div>
              </div>
            </template>

            <!-- Step 2: create / repair CoS -->
            <template v-else>
              <h1 ref="titleEl" tabindex="-1" class="ob-title compact">选择 Runtime，<br />创建你的 CoS</h1>
              <p class="ob-body">
                选择机器、Runtime、模型和名字。创建后 Hub 会启动 CoS，并带你进入主界面。
              </p>
              <div class="ob-setup ob-cos-setup" data-testid="setup-cos-step">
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

                  <div class="form-grid ob-leader-grid">
                    <label class="field">
                      <span class="field-label">机器</span>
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
                        所选机器没有上报任何 Runtime，请换一台机器或重新检测。
                      </span>
                    </label>
                  </div>

                  <p v-if="selectedNode && !selectedNodeUsable" class="ob-setup-warn" data-testid="setup-cos-node-warning">
                    所选机器当前不在线或没有可用 Runtime；可换一台机器，或重新检测后再试。
                  </p>

                  <label class="field">
                    <span class="field-label">模型</span>
                    <ModelPicker
                      v-if="cosModelOptions.length"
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
                    如果改了模型或机器，会先保存到 CoS 配置再启动；只改名字也会一并保存。
                  </p>
                </div>
              </div>
            </template>
          </main>

          <aside class="ob-visual" aria-live="polite">
            <div class="ob-plate" data-testid="setup-summary-plate">
              <div class="ob-plate-top">
                <span>{{ step === 1 ? '本机 / 01' : 'CoS / 02' }}</span>
                <span>{{ setupSummaryStatus }}</span>
              </div>

              <div
                v-for="check in setupSummaryChecks"
                :key="check.key"
                class="ob-preview-meta"
                data-testid="setup-summary-check"
                :data-check="check.key"
                :data-state="check.state"
              >
                <span>{{ check.label }}</span>
                <b>{{ check.stateLabel }}</b>
              </div>

              <p class="ob-setup-meta ob-plate-note" data-testid="setup-summary-next">{{ setupNextStep }}</p>
            </div>
          </aside>
        </section>
      </div>
    </div>

    <footer class="ob-foot">
      <span class="ob-foot-meta">两步开始 · 自托管 · 多 runtime</span>
      <div class="ob-actions">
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
  font-size: 10.5px;
  line-height: 1.6;
  color: var(--muted);
}

.ob-dsh-hint {
  margin-top: var(--space-1);
}

.ob-node-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-2-75) var(--space-3);
  border: 1px solid var(--hair);
  border-radius: 8px;
  background: var(--sheet);
}

.ob-node-identity {
  display: flex;
  align-items: center;
  gap: var(--space-2-5);
  min-width: 0;
}

.ob-node-identity > div {
  display: grid;
  gap: var(--space-0-5);
  min-width: 0;
}

.ob-node-identity b {
  font-family: var(--serif);
  font-size: 19px;
  font-weight: 500;
  line-height: 1.25;
}

.ob-node-identity .kicker {
  font-size: 9px;
  letter-spacing: .08em;
  color: var(--muted);
}

.ob-node-mark {
  width: 34px;
  height: 34px;
  flex: 0 0 34px;
  display: grid;
  place-items: center;
  border: 1px solid var(--hair-strong);
  border-radius: 8px;
  background: var(--sheet-2);
  color: var(--copper);
  font-family: var(--mono);
  font-size: 12px;
}

.ob-node-sub {
  font-size: 9.5px;
  color: var(--muted);
  overflow-wrap: anywhere;
}

.ob-summary-line {
  margin: 0;
  font-size: 12px;
  line-height: 1.7;
  color: var(--ink-2);
  overflow-wrap: anywhere;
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
  font-size: 11px;
  line-height: 1.65;
  color: var(--ink-2);
}

.ob-recheck-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.ob-other-machine {
  border-top: 1px solid var(--hair);
  padding-top: var(--space-3);
}

.ob-link-toggle {
  justify-self: start;
  padding: 0;
  border: 0;
  background: none;
  color: var(--copper-ink);
  font: inherit;
  font-size: 11.5px;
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
  border-radius: 3px;
}

.ob-join {
  display: grid;
  gap: var(--space-2);
  padding: var(--space-2-75) var(--space-3);
  border: 1px solid var(--hair);
  border-radius: 8px;
  background: var(--sheet-2);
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
  border-radius: 5px;
  background: var(--sheet);
  color: var(--ink-2);
  font-size: 10px;
  line-height: 1.65;
  overflow-wrap: anywhere;
  user-select: text;
}

.ob-cos-status {
  display: grid;
  gap: var(--space-1-5);
  padding: var(--space-3);
  border: 1px solid var(--hair);
  border-radius: 8px;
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
  font-size: 17px;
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
  font-size: 12px;
  line-height: 1.65;
  color: var(--ink-2);
  overflow-wrap: anywhere;
}

.ob-cos-setup .ob-leader-grid {
  margin-top: var(--space-1);
}

.ob-plate-note {
  margin-top: var(--space-3);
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

@media (max-width: 720px) {
  .setup-error-bar {
    width: calc(100% - var(--space-8));
    margin-top: var(--space-2);
  }

  .ob-node-card {
    align-items: flex-start;
  }
}
</style>
