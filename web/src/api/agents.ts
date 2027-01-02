import { api } from './client'
import { asRecord, listOf, pick, pickBool, pickNumber, pickString } from './normalize'
import type {
  Agent,
  AgentLastTurn,
  AgentStatus,
  CreateAgentInput,
  CreateLeaderInput,
  CustomSkill,
  EffectiveAgentConfig,
  EffectiveAgentPermissions,
  WorkspaceBinding,
} from './types'
import { runtimeDisplayName } from './meta'

const STATUS_MAP: Record<string, AgentStatus> = {
  idle: 'idle',
  ready: 'idle',
  created: 'idle',
  running: 'busy',
  working: 'busy',
  busy: 'busy',
  active: 'busy',
  turn_running: 'busy',
  starting: 'starting',
  starting_up: 'starting',
  pending: 'starting',
  stopped: 'stopped',
  stopped_by_user: 'stopped',
  archived: 'stopped',
  unreplied: 'unreplied',
  delivered_no_reply: 'unreplied',
  deliverednoreply: 'unreplied',
  offline: 'offline',
  disconnected: 'offline',
  stalled: 'stalled',
  unresponsive: 'stalled',
  timeout: 'stalled',
  error: 'error',
  failed: 'error',
  crashed: 'error',
}

function normalizeAgentStatus(raw: string): AgentStatus {
  if (!raw) return 'unknown'
  return STATUS_MAP[raw.toLowerCase()] ?? 'unknown'
}

function agentIdCandidates(record: Record<string, unknown>): string {
  return pickString(record, 'id', 'agentId', 'agent_id') ?? ''
}

function currentTaskOf(record: Record<string, unknown>): string | undefined {
  const direct =
    pickString(record, 'currentTaskTitle', 'current_task_title', 'currentTask', 'current_task') ?? undefined
  if (direct) return direct
  const task = asRecord(pick(record, 'task', 'currentTask'))
  return pickString(task, 'title', 'name', 'summary')
}

function normalizeRuntimeName(record: Record<string, unknown>): string {
  const runtime = asRecord(pick(record, 'runtime', 'adapter'))
  const id =
    pickString(record, 'runtime', 'runtimeName', 'runtime_name', 'runtimeId', 'runtime_id', 'adapter') ??
    pickString(runtime, 'id', 'name', 'kind') ??
    ''
  return id ? runtimeDisplayName(id) : '—'
}

function normalizeModel(record: Record<string, unknown>): string | undefined {
  const model = asRecord(pick(record, 'model'))
  return (
    pickString(record, 'model', 'modelName', 'model_name') ??
    pickString(model, 'id', 'name', 'model')
  )
}

function directRoomIdOf(record: Record<string, unknown>): string | undefined {
  const explicit =
    pickString(record, 'directRoomId', 'direct_room_id', 'bossRoomId', 'boss_room_id', 'directRoom', 'direct_room') ??
    undefined
  if (explicit) return explicit
  const rooms = listOf(record, 'rooms')
  for (const room of rooms) {
    const roomRecord = asRecord(room)
    const kind = (pickString(roomRecord, 'kind', 'type', 'roomKind', 'room_kind') ?? '').toLowerCase()
    if (kind === 'direct' || kind === 'boss') {
      const id = pickString(roomRecord, 'id', 'roomId', 'room_id')
      if (id) return id
    }
  }
  return pickString(record, 'roomId', 'room_id')
}

function normalizeCurrentRoom(raw: unknown): Agent['currentRoom'] {
  const record = asRecord(raw)
  const id = pickString(record, 'id', 'roomId', 'room_id')
  if (!id) return undefined
  return {
    id,
    kind: (pickString(record, 'kind', 'type') ?? '').toLowerCase(),
    title: pickString(record, 'title', 'name'),
  }
}

function normalizeLastTurn(raw: unknown): AgentLastTurn | undefined {
  const record = asRecord(raw)
  const status = pickString(record, 'status', 'state')
  if (!status) return undefined
  return {
    status,
    at: pickString(record, 'at', 'ts', 'updatedAt', 'updated_at'),
    roomId: pickString(record, 'roomId', 'room_id'),
  }
}

function normalizeCustomSkills(raw: unknown): CustomSkill[] {
  const list = Array.isArray(raw) ? raw : []
  const out: CustomSkill[] = []
  for (const item of list) {
    if (typeof item === 'string') {
      if (item.trim()) out.push({ name: item.trim() })
      continue
    }
    const record = asRecord(item)
    const name = pickString(record, 'name', 'id')
    if (!name) continue
    out.push({ name, description: pickString(record, 'description', 'desc') })
  }
  return out
}

export function normalizeEffectiveConfig(raw: unknown): EffectiveAgentConfig | undefined {
  const record = asRecord(raw)
  if (!Object.keys(record).length) return undefined
  const permissionsRecord = asRecord(pick(record, 'permissions'))
  const bool = (value: unknown): boolean | undefined =>
    typeof value === 'boolean' ? value : undefined
  const permissions: EffectiveAgentPermissions = {
    allowCreateNiuma: bool(pick(permissionsRecord, 'allowCreateNiuma', 'allow_create_niuma')),
    maxNiuma: pickNumber(permissionsRecord, 'maxNiuma', 'max_niuma'),
    requireApproval: bool(pick(permissionsRecord, 'requireApproval', 'require_approval', 'dangerousNeedsApproval')),
    workspaceAccess: bool(pick(permissionsRecord, 'workspaceAccess', 'workspace_access', 'allowWorkspaceOps')),
    networkAccess: bool(pick(permissionsRecord, 'networkAccess', 'network_access', 'allowNetwork')),
    allowWorkspaceOps: bool(pick(permissionsRecord, 'allowWorkspaceOps', 'allow_workspace_ops')),
    allowNetwork: bool(pick(permissionsRecord, 'allowNetwork', 'allow_network')),
    dangerousNeedsApproval: bool(pick(permissionsRecord, 'dangerousNeedsApproval', 'dangerous_needs_approval')),
  }
  // Effective skills may be hydrated repo rows ({id,title/name}) or plain ids.
  const skills = Array.isArray(record.skills)
    ? record.skills
        .map((item) => {
          if (typeof item === 'string') return item.trim()
          const row = asRecord(item)
          return pickString(row, 'id', 'skillId', 'skill_id', 'slug') ?? undefined
        })
        .filter((item): item is string => Boolean(item))
    : []
  return {
    role: pickString(record, 'role'),
    runtime: pickString(record, 'runtime'),
    model: pickString(record, 'model'),
    provider: pickString(record, 'provider'),
    roleTemplate: pickString(record, 'roleTemplate', 'role_template'),
    prompt: pickString(record, 'prompt', 'instructions'),
    personaTemplateId: pickString(record, 'personaTemplateId', 'persona_template_id'),
    skills,
    customSkills: normalizeCustomSkills(record.customSkills ?? record.custom_skills),
    permissions,
    defaultProjectId: pickString(record, 'defaultProjectId', 'default_project_id'),
    language: pickString(record, 'language'),
    inheritLeaderConfig: pickBool(record, 'inheritLeaderConfig', 'inherit_leader_config'),
  }
}

function normalizeInherited(raw: unknown): Record<string, boolean> | undefined {
  const record = asRecord(raw)
  if (!Object.keys(record).length) return undefined
  const out: Record<string, boolean> = {}
  for (const [key, value] of Object.entries(record)) {
    if (typeof value === 'boolean') out[key] = value
  }
  return out
}

export function normalizeWorkspace(raw: unknown): WorkspaceBinding | undefined {
  if (typeof raw === 'string') {
    const path = raw.trim()
    return path ? { path } : undefined
  }
  const record = asRecord(raw)
  const path = pickString(record, 'path', 'dir', 'workspace')
  if (!path) return undefined
  return {
    projectId: pickString(record, 'projectId', 'project_id'),
    path,
    branch: pickString(record, 'branch'),
  }
}

/** `brave-alice` → `Brave Alice` (fallback for old/partial responses; the hub now owns names). */
function displayNameFromSlug(slug: string): string {
  if (!slug || slug.includes('_')) return slug || '未命名 agent'
  return slug
    .split('-')
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(' ')
}

function normalizeAgentBase(payload: unknown): Agent {
  const record = asRecord(payload)
  const statusRaw = pickString(record, 'status', 'state', 'agentStatus', 'agent_status') ?? ''
  const id = agentIdCandidates(record)
  return {
    id,
    name: pickString(record, 'name', 'displayName', 'display_name', 'title') ?? displayNameFromSlug(id),
    role: pickString(record, 'role') ?? 'leader',
    runtime: normalizeRuntimeName(record),
    model: normalizeModel(record),
    provider: pickString(record, 'provider'),
    status: normalizeAgentStatus(statusRaw),
    statusRaw: statusRaw || 'unknown',
    archivedAt: pickString(record, 'archivedAt', 'archived_at') ?? undefined,
    directRoomId: directRoomIdOf(record),
    leaderId: pickString(record, 'leaderId', 'leader_id'),
    currentTask: currentTaskOf(record),
    currentTaskId: pickString(record, 'currentTaskId', 'current_task_id'),
    lastError: pickString(record, 'lastError', 'last_error') ?? undefined,
    lastErrorKind: pickString(record, 'lastErrorKind', 'last_error_kind') ?? undefined,
    lastErrorCode: pickString(record, 'lastErrorCode', 'last_error_code') ?? undefined,
    lastErrorAt: pickString(record, 'lastErrorAt', 'last_error_at') ?? undefined,
    activeRoomId: pickString(record, 'activeRoomId', 'active_room_id'),
    currentRoomId: pickString(record, 'currentRoomId', 'current_room_id', 'activeRoomId', 'active_room_id'),
    currentRoom: normalizeCurrentRoom(pick(record, 'currentRoom', 'current_room')),
    working: pickBool(record, 'working') === true ? true : undefined,
    workingRoomId: pickString(record, 'workingRoomId', 'working_room_id') ?? undefined,
    workingSince: pickString(record, 'workingSince', 'working_since') ?? undefined,
    restartPending: pickBool(record, 'restartPending', 'restart_pending') === true ? true : undefined,
    nodeId: pickString(record, 'nodeId', 'node_id'),
    nodeStatus: pickString(record, 'nodeStatus', 'node_status') ?? undefined,
    nodeName: pickString(record, 'nodeName', 'node_name') ?? undefined,
    roomId: pickString(record, 'roomId', 'room_id'),
    effectiveConfig: normalizeEffectiveConfig(pick(record, 'effectiveConfig', 'effective_config')),
    inherited: normalizeInherited(pick(record, 'inherited')),
    lastTurn: normalizeLastTurn(pick(record, 'lastTurn', 'last_turn')),
    lastMessage: pickString(record, 'lastMessage', 'last_message') ?? undefined,
    unreadCount: pickNumber(record, 'unreadCount', 'unread_count') ?? undefined,
    roleTemplate:
      pickString(record, 'roleTemplate', 'role_template') ??
      pickString(asRecord(pick(record, 'effectiveConfig', 'effective_config')), 'roleTemplate', 'role_template'),
    language:
      pickString(record, 'language') ??
      pickString(asRecord(pick(record, 'effectiveConfig', 'effective_config')), 'language'),
    worktree: pickString(record, 'worktree', 'worktreePath', 'worktree_path'),
    branch: pickString(record, 'branch', 'currentBranch', 'current_branch'),
    personaTemplateId:
      pickString(record, 'personaTemplateId', 'persona_template_id') ??
      pickString(asRecord(pick(record, 'effectiveConfig', 'effective_config')), 'personaTemplateId', 'persona_template_id'),
    workspace: undefined,
    workspaceBinding: undefined,
    createdAt: pickString(record, 'createdAt', 'created_at'),
  }
}

function withWorkspace(agent: Agent, record: Record<string, unknown>): Agent {
  const binding = normalizeWorkspace(pick(record, 'workspace', 'workspaceDir', 'workspace_dir'))
  const worktree = pickString(record, 'worktree', 'worktreePath', 'worktree_path')
  const branch = pickString(record, 'branch', 'currentBranch', 'current_branch')
  return {
    ...agent,
    workspaceBinding: binding ?? agent.workspaceBinding,
    workspace: binding?.path ?? worktree ?? agent.workspace,
    branch: branch ?? binding?.branch ?? agent.branch,
    worktree: worktree ?? agent.worktree,
  }
}

export function normalizeAgent(payload: unknown): Agent {
  const record = asRecord(payload)
  return withWorkspace(normalizeAgentBase(payload), record)
}

function extractAgent(payload: unknown): Agent | undefined {
  const record = asRecord(payload)
  const candidate = pick(record, 'agent') ?? payload
  const agent = normalizeAgent(candidate)
  return agent.id ? agent : undefined
}

export interface ListAgentsQuery {
  leaderId?: string
  role?: string
}

export async function listAgents(query: ListAgentsQuery = {}): Promise<Agent[]> {
  const data = await api.get<unknown>('/agents', {
    query: { leaderId: query.leaderId, role: query.role },
  })
  return listOf(data, 'agents', 'items', 'list')
    .map(normalizeAgent)
    .filter((agent) => Boolean(agent.id))
}

export async function getAgent(id: string): Promise<Agent> {
  return (await getAgentDetail(id)).agent
}

export interface AgentDetail {
  agent: Agent
  config: Record<string, unknown>
  effectiveConfig?: EffectiveAgentConfig
  inherited?: Record<string, boolean>
  roomId?: string
  activeRoomId?: string
  currentRoomId?: string
  workspace?: string
  workspaceBinding?: WorkspaceBinding
  worktree?: string
  branch?: string
}

/** GET /api/v1/agents/{id} → {agent, config, roomId, activeRoomId, currentRoomId, inherited, effectiveConfig, workspace, worktree, branch}. */
export async function getAgentDetail(id: string): Promise<AgentDetail> {
  const data = await api.get<unknown>(`/agents/${encodeURIComponent(id)}`)
  const record = asRecord(data)
  const agent = normalizeAgent(pick(record, 'agent') ?? data)
  const roomId = pickString(record, 'roomId', 'room_id')
  const currentRoomId = pickString(record, 'currentRoomId', 'current_room_id') ?? agent.currentRoomId
  const activeRoomId = pickString(record, 'activeRoomId', 'active_room_id') ?? agent.activeRoomId
  const effectiveConfig =
    normalizeEffectiveConfig(pick(record, 'effectiveConfig', 'effective_config')) ?? agent.effectiveConfig
  // Prefer the top-level `inherited` (backend fixed per lead); fall back to the
  // agent projection.
  const inherited = normalizeInherited(pick(record, 'inherited')) ?? agent.inherited
  const topWorkspace = normalizeWorkspace(pick(record, 'workspace'))
  const workspace = topWorkspace?.path ?? agent.workspace
  const workspaceBinding = topWorkspace ?? agent.workspaceBinding
  const worktree = pickString(record, 'worktree', 'worktreePath', 'worktree_path') ?? agent.worktree
  const branch =
    pickString(record, 'branch', 'currentBranch', 'current_branch') ??
    topWorkspace?.branch ??
    agent.branch
  return {
    agent: {
      ...agent,
      directRoomId: agent.role === 'niuma' ? undefined : (agent.directRoomId ?? roomId),
      currentRoomId,
      activeRoomId,
      effectiveConfig,
      inherited,
      workspace,
      workspaceBinding,
      worktree,
      branch,
    },
    config: asRecord(pick(record, 'config')),
    effectiveConfig,
    inherited,
    roomId,
    activeRoomId,
    currentRoomId,
    workspace,
    workspaceBinding,
    worktree,
    branch,
  }
}

/** Boss manual retry for an unreplied turn (D2 §8.1; shape pending hub). */
export async function retryAgent(id: string): Promise<Agent | undefined> {
  return extractAgent(await api.post<unknown>(`/agents/${encodeURIComponent(id)}/retry`, { timeoutMs: 30_000 }))
}

export async function createAgent(input: CreateLeaderInput | CreateAgentInput): Promise<Agent> {
  const body: Record<string, unknown> = {}
  // Display name is optional: blank/omitted → hub generates a name from the slug.
  const displayName = (input.name ?? '').trim()
  if (displayName) body.name = displayName
  const extended = input as CreateAgentInput
  if (input.runtime) body.runtime = input.runtime
  if (input.nodeId) body.nodeId = input.nodeId
  if (input.slug?.trim()) body.slug = input.slug.trim()
  if (input.provider?.trim()) body.provider = input.provider.trim()
  body.role = extended.role ?? 'leader'
  if (extended.leaderId) body.leaderId = extended.leaderId
  if (extended.roleTemplate) body.roleTemplate = extended.roleTemplate
  if (extended.prompt) body.prompt = extended.prompt
  if (extended.personaTemplateId) body.personaTemplateId = extended.personaTemplateId
  if (extended.skills?.length) body.skills = extended.skills
  if (extended.customSkills?.length) {
    body.customSkills = extended.customSkills.map((item) =>
      typeof item === 'string' ? { name: item } : item,
    )
  }
  if (extended.maxNiuma !== undefined) body.maxNiuma = extended.maxNiuma
  if (extended.allowCreateNiuma !== undefined) body.allowCreateNiuma = extended.allowCreateNiuma
  if (extended.projectId) body.projectId = extended.projectId
  else if (extended.defaultProjectId) body.defaultProjectId = extended.defaultProjectId
  if (extended.language) body.language = extended.language
  if (extended.inheritLeaderConfig !== undefined) body.inheritLeaderConfig = extended.inheritLeaderConfig
  if (extended.config) body.config = extended.config
  if (input.model) body.model = input.model
  const data = await api.post<unknown>('/agents', { body, timeoutMs: 30_000 })
  const record = asRecord(data)
  // POST /agents returns {agent, token, roomId} (token shown once — never stored).
  const roomId = pickString(record, 'roomId', 'room_id')
  const agent = extractAgent(data)
  if (agent) return { ...agent, directRoomId: agent.directRoomId ?? roomId }
  const id = pickString(record, 'agentId', 'agent_id', 'id') ?? ''
  return {
    id,
    name: displayName || displayNameFromSlug(id),
    role: extended.role ?? 'leader',
    leaderId: extended.leaderId,
    runtime: runtimeDisplayName(input.runtime),
    model: input.model,
    status: 'idle',
    statusRaw: 'created',
    directRoomId: extended.role === 'niuma' ? undefined : roomId,
  }
}

export interface AgentNameSuggestion {
  slug: string
  name: string
}

/** GET /agents/name-suggestion (task-32): generated slug + display name preview. */
export async function suggestAgentName(): Promise<AgentNameSuggestion> {
  const data = asRecord(await api.get<unknown>('/agents/name-suggestion', { timeoutMs: 15_000 }))
  const payload = asRecord(pick(data, 'suggestion') ?? data)
  return {
    slug: pickString(payload, 'slug', 'id') ?? '',
    name: pickString(payload, 'name', 'displayName', 'display_name') ?? '',
  }
}

export async function startAgent(id: string): Promise<Agent | undefined> {
  return extractAgent(await api.post<unknown>(`/agents/${encodeURIComponent(id)}/start`, { timeoutMs: 60_000 }))
}

export async function stopAgent(id: string): Promise<Agent | undefined> {
  return extractAgent(await api.post<unknown>(`/agents/${encodeURIComponent(id)}/stop`, { timeoutMs: 60_000 }))
}

export type RestartWhen = 'now' | 'idle'

export interface RestartAgentOptions {
  /**
   * PRD-03: `now` (or omitted) restarts immediately (stop → start);
   * `idle` queues a deferred restart while the agent is active and restarts
   * immediately when nothing is in flight.
   */
  when?: RestartWhen
}

/**
 * POST /agents/{id}/restart (M7 + PRD-03): stop→start; generic for cos + leaders.
 * `when: 'idle'` → `{"when":"idle"}` (deferred restart when idle); omitted/`now`
 * keeps the immediate restart with no body for existing callers.
 */
export async function restartAgent(
  id: string,
  options: RestartAgentOptions = {},
): Promise<Agent | undefined> {
  const body = options.when && options.when !== 'now' ? { when: options.when } : undefined
  const data = asRecord(
    await api.post<unknown>(`/agents/${encodeURIComponent(id)}/restart`, {
      ...(body ? { body } : {}),
      timeoutMs: 60_000,
    }),
  )
  return extractAgent(data) ?? extractAgent(pick(data, 'agent') ?? data)
}

/** POST /agents/{id}/reset-session (M7): clears session only, never knowledge. */
export async function resetAgentSession(id: string): Promise<Agent | undefined> {
  const data = asRecord(await api.post<unknown>(`/agents/${encodeURIComponent(id)}/reset-session`, { timeoutMs: 60_000 }))
  return extractAgent(data)
}

/** DELETE /agents/{id} (M7): soft-archive; cos → 403 COS_UNDELETABLE. */
export async function deleteAgent(id: string): Promise<void> {
  await api.delete<unknown>(`/agents/${encodeURIComponent(id)}`, { timeoutMs: 30_000 })
}

export interface AgentConfigPatchResult {
  agent?: Agent
  config: Record<string, unknown>
  effectiveConfig?: EffectiveAgentConfig
  inherited?: Record<string, boolean>
  /** True when the hub hot-reloaded a running niuma (skills contract §6). */
  hotReloaded?: boolean
  warning?: string
}

/**
 * PATCH /agents/{id}/config → detail + optional `hotReloaded` / `warning`
 * (skills v2 contract §6; fields are optional and normalized defensively).
 */
export async function patchAgentConfigResult(
  id: string,
  patch: Record<string, unknown>,
): Promise<AgentConfigPatchResult> {
  const data = asRecord(await api.patch<unknown>(`/agents/${encodeURIComponent(id)}/config`, { body: patch }))
  const agent = extractAgent(data)
  return {
    agent,
    config: asRecord(pick(data, 'config')),
    effectiveConfig: normalizeEffectiveConfig(pick(data, 'effectiveConfig', 'effective_config')) ?? agent?.effectiveConfig,
    inherited: normalizeInherited(pick(data, 'inherited')) ?? agent?.inherited,
    hotReloaded: pickBool(data, 'hotReloaded', 'hot_reloaded') ?? undefined,
    warning: pickString(data, 'warning', 'hint') ?? undefined,
  }
}

export async function patchAgentConfig(id: string, patch: Record<string, unknown>): Promise<Agent | undefined> {
  return (await patchAgentConfigResult(id, patch)).agent
}
