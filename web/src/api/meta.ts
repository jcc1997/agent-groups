import { api } from './client'
import { asRecord, asString, listOf, pick, pickBool, pickNumber, pickString, asRecord as recordOf } from './normalize'
import type {
  DshDefaults,
  MetaInfo,
  MetaViewer,
  PromptDefaults,
  RuntimeInfo,
  RuntimeState,
} from './types'

const RUNTIME_NAMES: Record<string, string> = {
  dsh: 'DSH',
  codex: 'Codex',
  claude: 'Claude Code',
  'claude-code': 'Claude Code',
  claudecode: 'Claude Code',
  pi: 'Pi',
  opencode: 'OpenCode',
  fake: 'Fake (dev/E2E)',
}

const RUNTIME_ORDER = ['dsh', 'codex', 'claude', 'pi', 'opencode', 'fake']

export function runtimeDisplayName(id: string): string {
  const key = id.toLowerCase()
  if (RUNTIME_NAMES[key]) return RUNTIME_NAMES[key]
  if (!id) return 'Runtime'
  return id.charAt(0).toUpperCase() + id.slice(1)
}

export function normalizeRuntimeId(id: string): string {
  const key = id.toLowerCase()
  if (key === 'claude-code' || key === 'claudecode') return 'claude'
  return key
}

function runtimeStateFrom(value: unknown): { state: RuntimeState; raw: string } {
  if (typeof value === 'boolean') return { state: value ? 'ready' : 'missing', raw: value ? 'ready' : 'missing' }
  const raw = asString(value)?.toLowerCase() ?? ''
  if (!raw) return { state: 'unknown', raw: '' }
  if (['ready', 'available', 'ok', 'found', 'detected', 'installed', 'on', 'pass'].includes(raw)) {
    return { state: 'ready', raw }
  }
  if (['missing', 'not_found', 'notfound', 'uninstalled', 'not_installed', 'no_binary', 'off', 'absent'].includes(raw)) {
    return { state: 'missing', raw }
  }
  if (raw.includes('unsupported') || raw.includes('incompatible') || raw.includes('too_old')) {
    return { state: 'unsupported', raw }
  }
  if (raw.includes('error') || raw.includes('fail') || raw.includes('broken')) {
    return { state: 'error', raw }
  }
  return { state: 'unknown', raw }
}

function normalizeModels(value: unknown): string[] {
  return listOf(value, 'models', 'availableModels', 'available_models')
    .map((item) => pickString(item, 'id', 'name', 'model') ?? asString(item))
    .filter((item): item is string => Boolean(item))
}

function normalizeRuntimeItem(idHint: string, value: unknown): RuntimeInfo {
  const record = asRecord(value)
  const nested = asRecord(record.runtime)
  const id = normalizeRuntimeId(
    pickString(record, 'id', 'name', 'runtime', 'runtimeId', 'runtime_id') ??
      pickString(nested, 'id', 'name') ??
      idHint,
  )
  // A plain string/bool value describes status only.
  const scalar = typeof value === 'string' || typeof value === 'boolean' ? value : undefined
  const stateSource =
    scalar ??
    pick(record, 'state', 'status', 'availability', 'available', 'detected', 'installed', 'present') ??
    pick(nested, 'state', 'status')
  const detected = runtimeStateFrom(stateSource)
  const readyFlag = pick(record, 'ready', 'available', 'detected', 'installed')
  const state = detected.state === 'unknown' && typeof readyFlag === 'boolean'
    ? (readyFlag ? 'ready' : 'missing')
    : detected.state
  const raw = detected.raw || idHint
  return {
    id,
    name: runtimeDisplayName(id),
    state,
    stateRaw: raw,
    version:
      pickString(record, 'version', 'detectedVersion', 'detected_version', 'ver') ??
      pickString(nested, 'version'),
    binPath:
      pickString(record, 'path', 'bin', 'binary', 'exec', 'binPath', 'bin_path') ??
      pickString(nested, 'path', 'bin'),
    message:
      pickString(record, 'message', 'error', 'hint', 'detail', 'reason') ??
      pickString(nested, 'message'),
    models: normalizeModels(record.models ?? record.availableModels ?? record.available_models),
    ...(state === 'unknown' && raw ? {} : {}),
  }
}

export function normalizeRuntimes(payload: unknown): RuntimeInfo[] {
  const source =
    pick(payload, 'runtimes', 'runtime', 'runtimeDetection', 'runtime_detection', 'detection') ??
    payload
  const collected: RuntimeInfo[] = []

  if (Array.isArray(source)) {
    for (const item of source) {
      const record = asRecord(item)
      const hint = pickString(record, 'id', 'name', 'runtime', 'runtimeId', 'runtime_id') ?? ''
      collected.push(normalizeRuntimeItem(hint, item))
    }
  } else if (source && typeof source === 'object') {
    for (const [key, value] of Object.entries(source as Record<string, unknown>)) {
      collected.push(normalizeRuntimeItem(key, value))
    }
  }

  const byId = new Map<string, RuntimeInfo>()
  for (const item of collected) {
    const existing = byId.get(item.id)
    if (!existing || (existing.state !== 'ready' && item.state === 'ready')) byId.set(item.id, item)
  }
  return [...byId.values()].sort((a, b) => {
    const ai = RUNTIME_ORDER.indexOf(a.id)
    const bi = RUNTIME_ORDER.indexOf(b.id)
    return (ai === -1 ? 99 : ai) - (bi === -1 ? 99 : bi)
  })
}

function normalizeLogs(value: unknown): Record<string, string> {
  const record = asRecord(value)
  const logs: Record<string, string> = {}
  for (const [key, item] of Object.entries(record)) {
    const path = asString(item)
    if (path) logs[key] = path
  }
  return logs
}

function normalizeMeta(payload: unknown): MetaInfo {
  const data = recordOf(payload)
  const runtimes = normalizeRuntimes(data)
  const viewer = normalizeMetaViewer(data)
  return {
    version: pickString(data, 'version', 'hubVersion', 'hub_version') ?? '',
    apiVersion: pickString(data, 'apiVersion', 'api_version'),
    dbSchemaVersion: pickNumber(data, 'dbSchemaVersion', 'db_schema_version', 'schemaVersion'),
    dataDir: pickString(data, 'dataDir', 'data_dir'),
    publicUrl: pickString(data, 'publicUrl', 'public_url'),
    startedAt: pickString(data, 'startedAt', 'started_at'),
    logPath: pickString(data, 'logPath', 'log_path'),
    logDir: pickString(data, 'logDir', 'log_dir'),
    logs: normalizeLogs(pick(data, 'logs')),
    runtimes,
    // GET /meta gains onboardingCompleted (task-32); tolerate nested shapes.
    onboardingCompleted:
      pick(data, 'onboardingCompleted', 'onboarding_completed') === true ||
      asRecord(pick(data, 'onboarding')).completed === true ||
      pick(asRecord(pick(data, 'onboarding')), 'completed', 'onboardingCompleted') === true,
    // B4: completed onboarding, but no cos yet. This is a one-time
    // "create the cos from /leaders" state — never a re-run of setup.
    needsCoS:
      pick(data, 'needsCoS', 'needs_cos') === true ||
      asRecord(pick(data, 'onboarding')).needsCoS === true,
    dshDefaults: normalizeDshDefaults(pick(data, 'dshDefaults', 'dsh_defaults')),
    promptDefaults: normalizePromptDefaults(pick(data, 'promptDefaults', 'prompt_defaults')),
    ...(viewer ? { viewer } : {}),
  }
}

function normalizeMetaViewer(data: Record<string, unknown>): MetaViewer | undefined {
  const record = asRecord(pick(data, 'viewer', 'viewerInfo', 'viewer_info', 'principal'))
  const kind =
    pickString(data, 'viewerKind', 'viewer_kind', 'tokenKind', 'token_kind') ??
    pickString(record, 'kind', 'tokenKind', 'token_kind')
  const role =
    pickString(data, 'viewerRole', 'viewer_role') ?? pickString(record, 'role')
  const agentId = pickString(record, 'agentId', 'agent_id', 'id')
  if (!kind && !role && !agentId) return undefined
  const kindLower = (kind ?? '').trim().toLowerCase()
  const effectiveRole =
    role ?? (kindLower === 'boss' ? 'boss' : kindLower === 'cos' ? 'cos' : undefined)
  return {
    ...(kind ? { kind } : {}),
    ...(effectiveRole ? { role: effectiveRole } : {}),
    ...(agentId ? { agentId } : {}),
  }
}

export function normalizePromptDefaults(value: unknown): PromptDefaults | undefined {
  const record = asRecord(value)
  if (!Object.keys(record).length) return undefined
  const platformIntro = pickString(record, 'platformIntro', 'platform_intro')
  const collaborationWorkflow = pickString(record, 'collaborationWorkflow', 'collaboration_workflow')
  return {
    commonPrompt:
      pickString(record, 'commonPrompt', 'common_prompt') ??
      platformIntro ??
      collaborationWorkflow,
    cosPrompt: pickString(record, 'cosPrompt', 'cos_prompt'),
    leaderPrompt: pickString(record, 'leaderPrompt', 'leader_prompt'),
    niumaPrompt: pickString(record, 'niumaPrompt', 'niuma_prompt'),
    platformIntro,
    collaborationWorkflow,
    hardRules: pickString(record, 'hardRules', 'hard_rules'),
    defaultCoSPersona: pickString(record, 'defaultCoSPersona', 'default_cos_persona'),
    defaultNiumaPersona: pickString(record, 'defaultNiumaPersona', 'default_niuma_persona'),
    defaultLeaderTemplateId: pickString(record, 'defaultLeaderTemplateId', 'default_leader_template_id'),
    promptVersion: pickString(record, 'promptVersion', 'prompt_version'),
  }
}

function normalizeDshDefaults(value: unknown): DshDefaults | undefined {
  const record = asRecord(value)
  if (!Object.keys(record).length) return undefined
  return {
    model: pickString(record, 'model'),
    provider: pickString(record, 'provider'),
    profile: pickString(record, 'profile'),
    source: pickString(record, 'source'),
    credentialsAvailable: pickBool(record, 'credentialsAvailable', 'credentials_available') === true,
  }
}

export async function getMeta(): Promise<MetaInfo> {
  return normalizeMeta(await api.get<unknown>('/meta'))
}
