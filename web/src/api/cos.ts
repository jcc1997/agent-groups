import { ApiError, api } from './client'
import { asRecord, listOf, omitEmpty, pick, pickNumber, pickString } from './normalize'
import { normalizeAgent, normalizeEffectiveConfig, normalizeWorkspace } from './agents'
import type {
  Agent,
  CreateCoSInput,
  CreateCoSResult,
  CoSInfo,
} from './types'

/**
 * M7 CoS API (backend plan §3).
 * - GET  /api/v1/cos            → 404 COS_NOT_CREATED when absent
 * - POST /api/v1/cos            → one-time creation; 409 COS_EXISTS
 * Config save / restart / reset-session reuse `api/agents.ts`.
 */

export function isCoSNotFound(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    (error.code === 'COS_NOT_CREATED' || (error.status === 404 && error.code === 'NOT_FOUND'))
  )
}

function normalizeCoSSkills(raw: unknown, fallback: string[]): string[] {
  const items = listOf(raw)
    .map((item) => {
      if (typeof item === 'string') return item.trim()
      const row = asRecord(item)
      return pickString(row, 'id', 'skillId', 'skill_id', 'slug') ?? ''
    })
    .filter(Boolean)
  return items.length ? items : fallback
}

function normalizeCurrentRoom(raw: unknown): CoSInfo['currentRoom'] {
  const record = asRecord(raw)
  const id = pickString(record, 'id', 'roomId', 'room_id')
  if (!id) return undefined
  return {
    id,
    kind: (pickString(record, 'kind', 'type') ?? '').toLowerCase(),
    title: pickString(record, 'title', 'name'),
  }
}

export function normalizeCoSInfo(payload: unknown): CoSInfo {
  const record = asRecord(payload)
  let agent = normalizeAgent(pick(record, 'agent') ?? payload)
  const topWorkspace = normalizeWorkspace(pick(record, 'workspace', 'workspaceDir', 'workspace_dir'))
  if (topWorkspace && !agent.workspace && !agent.workspaceBinding) {
    agent = { ...agent, workspace: topWorkspace.path, workspaceBinding: topWorkspace }
  }
  const config = asRecord(pick(record, 'config'))
  const effectiveConfig =
    normalizeEffectiveConfig(pick(record, 'effectiveConfig', 'effective_config')) ??
    agent.effectiveConfig ??
    normalizeEffectiveConfig(config)
  const currentRoom = normalizeCurrentRoom(pick(record, 'currentRoom', 'current_room'))
  const roomId =
    pickString(record, 'roomId', 'room_id', 'currentRoomId', 'current_room_id') ??
    currentRoom?.id ??
    agent.currentRoomId ??
    agent.roomId ??
    ''
  const prompt =
    pickString(record, 'prompt', 'systemPrompt', 'system_prompt') ??
    effectiveConfig?.prompt ??
    pickString(config, 'prompt', 'systemPrompt', 'system_prompt') ??
    ''
  const skills = normalizeCoSSkills(
    pick(record, 'skills'),
    effectiveConfig?.skills ?? [],
  )
  return {
    agent,
    config,
    effectiveConfig,
    prompt,
    skills,
    currentRoomId: pickString(record, 'currentRoomId', 'current_room_id') ?? currentRoom?.id ?? roomId,
    currentRoom,
    roomId,
    unreadCount: pickNumber(record, 'unreadCount', 'unread_count') ?? 0,
  }
}

/** Returns null when the instance has no cos yet (404 COS_NOT_CREATED). */
export async function getCoS(): Promise<CoSInfo | null> {
  try {
    const data = await api.get<unknown>('/cos')
    return normalizeCoSInfo(data)
  } catch (error) {
    if (isCoSNotFound(error)) return null
    throw error
  }
}

export async function createCoS(input: CreateCoSInput): Promise<CreateCoSResult> {
  const body = omitEmpty({
    runtime: input.runtime,
    model: input.model,
    provider: input.provider,
    name: input.name,
    prompt: input.prompt ?? input.systemPrompt,
    systemPrompt: input.systemPrompt,
    skills: input.skills,
    nodeId: input.nodeId,
  })
  const data = asRecord(await api.post<unknown>('/cos', { body, timeoutMs: 45_000 }))
  const agent = normalizeAgent(pick(data, 'agent') ?? data) as Agent
  return {
    agent,
    token: pickString(data, 'token'),
    roomId: pickString(data, 'roomId', 'room_id', 'currentRoomId', 'current_room_id') ?? '',
    config: asRecord(pick(data, 'config')),
    currentRoomId: pickString(data, 'currentRoomId', 'current_room_id', 'roomId', 'room_id'),
  }
}
