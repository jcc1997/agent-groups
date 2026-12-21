import { api } from './client'
import { asRecord, asString, listOf, omitEmpty, pick, pickNumber, pickString } from './normalize'
import type { AcceptanceAuditRow, AcceptanceListItem, AcceptanceOutcomeResult } from './types'

/** Normalize one string array (bare or under a wrapper key). */
function stringList(value: unknown): string[] {
  return listOf(value)
    .map((item) => (typeof item === 'string' ? item.trim() : asString(item) ?? ''))
    .filter(Boolean)
}

export function normalizeAcceptanceListItem(payload: unknown): AcceptanceListItem {
  const record = asRecord(payload)
  return {
    id: pickString(record, 'id', 'acceptanceId', 'acceptance_id') ?? '',
    requirementId: pickString(record, 'requirementId', 'requirement_id') ?? '',
    requirementIds: stringList(pick(record, 'requirementIds', 'requirement_ids') ?? []),
    requirementTitle: pickString(record, 'requirementTitle', 'requirement_title') ?? '',
    requirementTitles: stringList(pick(record, 'requirementTitles', 'requirement_titles') ?? []),
    requirementStatus: pickString(record, 'requirementStatus', 'requirement_status') ?? '',
    projectId: pickString(record, 'projectId', 'project_id') ?? '',
    projectName: pickString(record, 'projectName', 'project_name') ?? '',
    round: pickNumber(record, 'round') ?? 0,
    leaderId: pickString(record, 'leaderId', 'leader_id') ?? '',
    leaderName: pickString(record, 'leaderName', 'leader_name') ?? '',
    leaderStatus: pickString(record, 'leaderStatus', 'leader_status') ?? '',
    roomId: pickString(record, 'roomId', 'room_id') ?? '',
    roomStatus: pickString(record, 'roomStatus', 'room_status') ?? '',
    status: (pickString(record, 'status', 'state') ?? '').toLowerCase(),
    summary: pickString(record, 'summary') ?? '',
    howVerified: pickString(record, 'howVerified', 'how_verified') ?? '',
    knownLimits: pickString(record, 'knownLimits', 'known_limits') ?? '',
    branch: pickString(record, 'branch') ?? '',
    evidence: stringList(pick(record, 'evidence') ?? []),
    urls: stringList(pick(record, 'urls') ?? []),
    images: stringList(pick(record, 'images') ?? []),
    prs: stringList(pick(record, 'prs') ?? []),
    shas: stringList(pick(record, 'shas') ?? []),
    checks: stringList(pick(record, 'checks') ?? []),
    submittedAt: pickString(record, 'submittedAt', 'submitted_at', 'createdAt', 'created_at') ?? '',
    resolvedAt: pickString(record, 'resolvedAt', 'resolved_at'),
    ageHours: pickNumber(record, 'ageHours', 'age_hours') ?? 0,
    flags: stringList(pick(record, 'flags') ?? []),
    supersedeCandidates: stringList(pick(record, 'supersedeCandidates', 'supersede_candidates') ?? []),
  }
}

export interface AcceptanceListQuery {
  status?: string
  requirementId?: string
}

/** GET /api/v1/acceptances (Boss). The pending queue calls status=submitted. */
export async function listAcceptances(query: AcceptanceListQuery = {}): Promise<AcceptanceListItem[]> {
  const data = await api.get<unknown>('/acceptances', {
    query: omitEmpty({ status: query.status, requirementId: query.requirementId }),
  })
  const record = asRecord(data)
  return listOf(record, 'acceptances', 'items', 'list')
    .map(normalizeAcceptanceListItem)
    .filter((item) => Boolean(item.id))
}

function normalizeOutcome(payload: unknown): AcceptanceOutcomeResult {
  const record = asRecord(payload)
  const acceptance = asRecord(pick(record, 'acceptance'))
  const requirement = asRecord(pick(record, 'requirement'))
  const roomRecord = asRecord(pick(record, 'room'))
  return {
    acceptance: {
      id: pickString(acceptance, 'id') ?? '',
      requirementId: pickString(acceptance, 'requirementId', 'requirement_id') ?? '',
      leaderId: pickString(acceptance, 'leaderId', 'leader_id') ?? '',
      roomId: pickString(acceptance, 'roomId', 'room_id') ?? '',
      round: pickNumber(acceptance, 'round') ?? 0,
      status: pickString(acceptance, 'status') ?? '',
      resolvedAt: pickString(acceptance, 'resolvedAt', 'resolved_at'),
    },
    requirement: {
      id: pickString(requirement, 'id') ?? '',
      status: pickString(requirement, 'status') ?? '',
      closedAt: pickString(requirement, 'closedAt', 'closed_at'),
    },
    room: pickString(roomRecord, 'id') ? { id: pickString(roomRecord, 'id') ?? '', status: pickString(roomRecord, 'status') ?? '' } : undefined,
    changed: pick(record, 'changed') === true,
    message: pick(record, 'message'),
  }
}

/** POST /api/v1/acceptances/{id}/reject — reason required. */
export async function rejectAcceptance(acceptanceId: string, reason: string): Promise<AcceptanceOutcomeResult> {
  const data = await api.post<unknown>(`/acceptances/${encodeURIComponent(acceptanceId)}/reject`, {
    body: { reason },
    timeoutMs: 25_000,
  })
  return normalizeOutcome(data)
}

/** POST /api/v1/acceptances/{id}/supersede — reason required; replacement optional. */
export async function supersedeAcceptance(
  acceptanceId: string,
  reason: string,
  supersededBy?: string,
): Promise<AcceptanceOutcomeResult> {
  const data = await api.post<unknown>(`/acceptances/${encodeURIComponent(acceptanceId)}/supersede`, {
    body: omitEmpty({ reason, supersededBy: supersededBy?.trim() }),
    timeoutMs: 25_000,
  })
  return normalizeOutcome(data)
}

/** GET /api/v1/acceptances/{id}/audits — outcome trail (submit/decision/withdraw/supersede). */
export async function listAcceptanceAudits(acceptanceId: string): Promise<AcceptanceAuditRow[]> {
  const data = await api.get<unknown>(`/acceptances/${encodeURIComponent(acceptanceId)}/audits`)
  const record = asRecord(data)
  return listOf(record, 'audits', 'items', 'list').map((entry) => {
    const row = asRecord(entry)
    return {
      id: pickNumber(row, 'id') ?? 0,
      actorId: pickString(row, 'actorId', 'actor_id') ?? '',
      action: pickString(row, 'action') ?? '',
      target: pickString(row, 'target'),
      detail: pick(row, 'detail'),
      createdAt: pickString(row, 'createdAt', 'created_at') ?? '',
      delegatedBy: pickString(row, 'delegatedBy', 'delegated_by'),
      roomId: pickString(row, 'roomId', 'room_id'),
      sourceMessageId: pickString(row, 'sourceMessageId', 'source_message_id'),
    }
  })
}

/**
 * POST /api/v1/acceptances/{id}/approve — direct Boss approval.
 * Needs no acceptance room / leader member row; optional note is recorded on
 * the decision audit and the leader notice (when the leader still exists).
 */
export async function approveAcceptance(acceptanceId: string, note?: string): Promise<AcceptanceOutcomeResult> {
  const data = await api.post<unknown>(`/acceptances/${encodeURIComponent(acceptanceId)}/approve`, {
    body: note?.trim() ? { note: note.trim() } : {},
    timeoutMs: 25_000,
  })
  return normalizeOutcome(data)
}
