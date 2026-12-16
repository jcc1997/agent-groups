import { api } from './client'
import { asRecord, listOf, pick, pickString } from './normalize'
import type { AgentSite, AgentSiteRoom } from './types'

/** M7 `GET /api/v1/sites` — every principal's current room (server-owned). */

function normalizeRoom(raw: unknown, fallbackId: string): AgentSiteRoom {
  const record = asRecord(raw)
  return {
    id: pickString(record, 'id', 'roomId', 'room_id') ?? fallbackId,
    kind: (pickString(record, 'kind', 'type', 'roomKind', 'room_kind') ?? '').toLowerCase(),
    title: pickString(record, 'title', 'name'),
  }
}

export function normalizeAgentSite(payload: unknown): AgentSite {
  const record = asRecord(payload)
  const agentId = pickString(record, 'agentId', 'agent_id', 'id') ?? ''
  const currentRoomId =
    pickString(record, 'currentRoomId', 'current_room_id', 'roomId', 'room_id') ??
    pickString(asRecord(pick(record, 'room')), 'id') ??
    ''
  return {
    agentId,
    role: (pickString(record, 'role', 'kind') ?? '').toLowerCase(),
    displayName: pickString(record, 'displayName', 'display_name', 'name'),
    currentRoomId,
    room: normalizeRoom(pick(record, 'room'), currentRoomId),
    updatedAt: pickString(record, 'updatedAt', 'updated_at'),
  }
}

export async function listSites(): Promise<AgentSite[]> {
  const data = await api.get<unknown>('/sites')
  return listOf(data, 'sites', 'items', 'list')
    .map(normalizeAgentSite)
    .filter((site) => Boolean(site.agentId))
}
