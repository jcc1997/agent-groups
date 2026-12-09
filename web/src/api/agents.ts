import { api } from './client'
import { asRecord, listOf, pick, pickString } from './normalize'
import type { Agent, AgentStatus, CreateLeaderInput } from './types'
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

export function normalizeAgent(payload: unknown): Agent {
  const record = asRecord(payload)
  const statusRaw = pickString(record, 'status', 'state', 'agentStatus', 'agent_status') ?? ''
  return {
    id: agentIdCandidates(record),
    name: pickString(record, 'name', 'displayName', 'display_name', 'title') ?? '未命名 leader',
    role: pickString(record, 'role') ?? 'leader',
    runtime: normalizeRuntimeName(record),
    model: normalizeModel(record),
    status: normalizeAgentStatus(statusRaw),
    statusRaw: statusRaw || 'unknown',
    directRoomId: directRoomIdOf(record),
    workspace:
      pickString(record, 'workspace', 'workspaceDir', 'workspace_dir', 'cwd', 'home', 'workdir') ?? undefined,
    createdAt: pickString(record, 'createdAt', 'created_at'),
  }
}

function extractAgent(payload: unknown): Agent | undefined {
  const record = asRecord(payload)
  const candidate = pick(record, 'agent') ?? payload
  const agent = normalizeAgent(candidate)
  return agent.id ? agent : undefined
}

export async function listAgents(): Promise<Agent[]> {
  const data = await api.get<unknown>('/agents')
  return listOf(data, 'agents', 'items', 'list')
    .map(normalizeAgent)
    .filter((agent) => Boolean(agent.id))
}

export async function getAgent(id: string): Promise<Agent> {
  const data = await api.get<unknown>(`/agents/${encodeURIComponent(id)}`)
  const record = asRecord(data)
  const agent = normalizeAgent(pick(record, 'agent') ?? data)
  const roomId = pickString(record, 'roomId', 'room_id')
  return { ...agent, directRoomId: agent.directRoomId ?? roomId }
}

export async function createAgent(input: CreateLeaderInput): Promise<Agent> {
  const body: Record<string, unknown> = {
    name: input.name.trim(),
    runtime: input.runtime,
    role: 'leader',
  }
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
    name: input.name.trim(),
    role: 'leader',
    runtime: runtimeDisplayName(input.runtime),
    model: input.model,
    status: 'idle',
    statusRaw: 'created',
    directRoomId: roomId,
  }
}

export async function startAgent(id: string): Promise<Agent | undefined> {
  return extractAgent(await api.post<unknown>(`/agents/${encodeURIComponent(id)}/start`, { timeoutMs: 60_000 }))
}

export async function stopAgent(id: string): Promise<Agent | undefined> {
  return extractAgent(await api.post<unknown>(`/agents/${encodeURIComponent(id)}/stop`, { timeoutMs: 60_000 }))
}

export async function patchAgentConfig(id: string, patch: Record<string, unknown>): Promise<Agent | undefined> {
  return extractAgent(await api.patch<unknown>(`/agents/${encodeURIComponent(id)}/config`, { body: patch }))
}
