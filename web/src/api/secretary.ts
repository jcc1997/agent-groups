import { ApiError, api } from './client'
import { asRecord, listOf, omitEmpty, pick, pickNumber, pickString } from './normalize'
import { normalizeAgent, normalizeEffectiveConfig } from './agents'
import type {
  Agent,
  CreateSecretaryInput,
  CreateSecretaryResult,
  SecretaryInfo,
} from './types'

/**
 * M7 Secretary API (backend plan §3).
 * - GET  /api/v1/secretary            → 404 SECRETARY_NOT_CREATED when absent
 * - POST /api/v1/secretary            → one-time creation; 409 SECRETARY_EXISTS
 * Config save / restart / reset-session reuse `api/agents.ts`.
 */

export function isSecretaryNotFound(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    (error.code === 'SECRETARY_NOT_CREATED' || (error.status === 404 && error.code === 'NOT_FOUND'))
  )
}

function normalizeSecretarySkills(raw: unknown, fallback: string[]): string[] {
  const items = listOf(raw)
    .map((item) => {
      if (typeof item === 'string') return item.trim()
      const row = asRecord(item)
      return pickString(row, 'id', 'skillId', 'skill_id', 'slug') ?? ''
    })
    .filter(Boolean)
  return items.length ? items : fallback
}

function normalizeCurrentRoom(raw: unknown): SecretaryInfo['currentRoom'] {
  const record = asRecord(raw)
  const id = pickString(record, 'id', 'roomId', 'room_id')
  if (!id) return undefined
  return {
    id,
    kind: (pickString(record, 'kind', 'type') ?? '').toLowerCase(),
    title: pickString(record, 'title', 'name'),
  }
}

export function normalizeSecretaryInfo(payload: unknown): SecretaryInfo {
  const record = asRecord(payload)
  const agent = normalizeAgent(pick(record, 'agent') ?? payload)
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
  const skills = normalizeSecretarySkills(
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

/** Returns null when the instance has no secretary yet (404 SECRETARY_NOT_CREATED). */
export async function getSecretary(): Promise<SecretaryInfo | null> {
  try {
    const data = await api.get<unknown>('/secretary')
    return normalizeSecretaryInfo(data)
  } catch (error) {
    if (isSecretaryNotFound(error)) return null
    throw error
  }
}

export async function createSecretary(input: CreateSecretaryInput): Promise<CreateSecretaryResult> {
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
  const data = asRecord(await api.post<unknown>('/secretary', { body, timeoutMs: 45_000 }))
  const agent = normalizeAgent(pick(data, 'agent') ?? data) as Agent
  return {
    agent,
    token: pickString(data, 'token'),
    roomId: pickString(data, 'roomId', 'room_id', 'currentRoomId', 'current_room_id') ?? '',
    config: asRecord(pick(data, 'config')),
    currentRoomId: pickString(data, 'currentRoomId', 'current_room_id', 'roomId', 'room_id'),
  }
}
