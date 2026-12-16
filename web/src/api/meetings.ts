import { api } from './client'
import { asRecord, listOf, omitEmpty, pick, pickString } from './normalize'
import type {
  CloseMeetingResult,
  ConfirmMeetingResult,
  CreateMeetingInput,
  MeetingDetail,
  MeetingParticipant,
  MeetingSummary,
} from './types'

/**
 * M7 global meetings API (backend plan §3).
 * - GET  /api/v1/meetings?status=&projectId=
 * - GET  /api/v1/meetings/{id}
 * - POST /api/v1/meetings/{id}/confirm   → {meetingId, roomId, status, participants, entered}
 * - POST /api/v1/meetings/{id}/close     → requested→cancelled, open→closed
 * - POST /api/v1/meetings                → boss create (open)
 */

function normalizeParticipant(raw: unknown): MeetingParticipant | undefined {
  if (typeof raw === 'string') return { agentId: raw }
  const record = asRecord(raw)
  const agentId = pickString(record, 'agentId', 'agent_id', 'id')
  if (!agentId) return undefined
  return {
    agentId,
    role: pickString(record, 'role'),
    name: pickString(record, 'name', 'displayName', 'display_name'),
  }
}

export function normalizeMeetingSummary(payload: unknown): MeetingSummary {
  const record = asRecord(payload)
  const participants = listOf(record, 'participants')
    .map(normalizeParticipant)
    .filter((item): item is MeetingParticipant => Boolean(item))
  const explicitIds = listOf(record, 'participantIds', 'participant_ids')
    .map((item) => {
      if (typeof item === 'string') return item
      const row = asRecord(item)
      return pickString(row, 'agentId', 'agent_id', 'id') ?? ''
    })
    .filter(Boolean)
  const participantIds = explicitIds.length ? explicitIds : participants.map((item) => item.agentId)
  return {
    id: pickString(record, 'id', 'meetingId', 'meeting_id') ?? '',
    roomId: pickString(record, 'roomId', 'room_id'),
    title: pickString(record, 'title', 'name') ?? '会议',
    agenda: pickString(record, 'agenda', 'summary'),
    status: (pickString(record, 'status', 'state') ?? 'requested').toLowerCase(),
    createdBy: pickString(record, 'createdBy', 'created_by'),
    projectId: pickString(record, 'projectId', 'project_id'),
    requirementId: pickString(record, 'requirementId', 'requirement_id'),
    createdAt: pickString(record, 'createdAt', 'created_at'),
    confirmedAt: pickString(record, 'confirmedAt', 'confirmed_at'),
    closedAt: pickString(record, 'closedAt', 'closed_at'),
    minutes: pickString(record, 'minutes'),
    decisions: pickString(record, 'decisions'),
    unresolved: pickString(record, 'unresolved'),
    participants: participants.length
      ? participants
      : participantIds.map((agentId) => ({ agentId })),
  }
}

export interface ListMeetingsQuery {
  status?: string
  projectId?: string
}

export async function listMeetings(query: ListMeetingsQuery = {}): Promise<MeetingSummary[]> {
  const data = await api.get<unknown>('/meetings', {
    query: { status: query.status, projectId: query.projectId },
  })
  return listOf(data, 'meetings', 'items', 'list')
    .map(normalizeMeetingSummary)
    .filter((meeting) => Boolean(meeting.id))
}

export async function getMeeting(id: string): Promise<MeetingDetail> {
  const data = await api.get<unknown>(`/meetings/${encodeURIComponent(id)}`)
  return normalizeMeetingSummary(pick(asRecord(data), 'meeting') ?? data)
}

export async function confirmMeeting(id: string): Promise<ConfirmMeetingResult> {
  const data = asRecord(await api.post<unknown>(`/meetings/${encodeURIComponent(id)}/confirm`, { timeoutMs: 45_000 }))
  const participants = listOf(data, 'participants')
    .map(normalizeParticipant)
    .filter((item): item is MeetingParticipant => Boolean(item))
  return {
    meetingId: pickString(data, 'meetingId', 'meeting_id', 'id') ?? id,
    roomId: pickString(data, 'roomId', 'room_id') ?? '',
    status: (pickString(data, 'status', 'state') ?? 'open').toLowerCase(),
    participants: participants.length ? participants : undefined,
    entered: typeof data.entered === 'boolean' ? data.entered : undefined,
  }
}

/**
 * POST /meetings/{id}/close → `{meetingId, roomId, status, restored, stayed}`.
 * It is NOT a full meeting projection; never normalize it into a MeetingSummary
 * (that would overwrite title/createdAt/participants with empty values).
 */
export async function closeMeeting(id: string): Promise<CloseMeetingResult> {
  const data = asRecord(await api.post<unknown>(`/meetings/${encodeURIComponent(id)}/close`, { timeoutMs: 30_000 }))
  const nested = asRecord(pick(data, 'meeting'))
  const meeting = Object.keys(nested).length ? normalizeMeetingSummary(nested) : undefined
  const idList = (key: string): string[] | undefined => {
    const values = listOf(data, key)
      .map((item) => (typeof item === 'string' ? item : pickString(asRecord(item), 'agentId', 'agent_id', 'id') ?? ''))
      .filter(Boolean)
    return values.length ? values : undefined
  }
  return {
    meetingId: pickString(data, 'meetingId', 'meeting_id', 'id') ?? meeting?.id ?? id,
    roomId: pickString(data, 'roomId', 'room_id') ?? meeting?.roomId,
    status: (pickString(data, 'status', 'state') ?? meeting?.status ?? 'closed').toLowerCase(),
    restored: idList('restored'),
    stayed: idList('stayed'),
    ...(meeting ? { meeting } : {}),
  }
}

export async function createMeeting(input: CreateMeetingInput): Promise<ConfirmMeetingResult> {
  const body = omitEmpty({
    title: input.title.trim(),
    agenda: input.agenda?.trim(),
    participantIds: input.participantIds,
    projectId: input.projectId,
    requirementId: input.requirementId,
  })
  const data = asRecord(await api.post<unknown>('/meetings', { body, timeoutMs: 45_000 }))
  return {
    meetingId: pickString(data, 'meetingId', 'meeting_id', 'id') ?? '',
    roomId: pickString(data, 'roomId', 'room_id') ?? '',
    status: (pickString(data, 'status', 'state') ?? 'open').toLowerCase(),
    entered: typeof data.entered === 'boolean' ? data.entered : undefined,
  }
}
