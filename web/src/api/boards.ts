import { api, ApiError } from './client'
import { asRecord, listOf, pick, pickNumber, pickString } from './normalize'
import type {
  BoardBadLine,
  BoardConflict,
  BoardEditResult,
  BoardNode,
  BoardOp,
  BoardReadResult,
} from './types'

/* -------------------- project whiteboard (.board.jsonl) ------------------ */

function rawString(value: unknown): string | undefined {
  return typeof value === 'string' ? value : undefined
}

function boardDocHref(projectId: string, path: string): string {
  const encoded = path
    .split('/')
    .filter(Boolean)
    .map((segment) => encodeURIComponent(segment))
    .join('/')
  return `/projects/${encodeURIComponent(projectId)}/docs${encoded ? `/${encoded}` : ''}`
}

/** Normalize one BoardNodeView (missing/unknown fields never throw). */
export function normalizeBoardNode(payload: unknown): BoardNode | undefined {
  const record = asRecord(payload)
  const id = pickString(record, 'id', 'nodeId', 'node_id') ?? ''
  if (!id) return undefined
  const text = rawString(pick(record, 'text', 'content'))
  const url = rawString(pick(record, 'url'))
  const href = pickString(record, 'href')
  return {
    id,
    rev: pickNumber(record, 'rev', 'revision') ?? 0,
    type: (pickString(record, 'type') ?? '').toLowerCase(),
    ...(text !== undefined ? { text } : {}),
    ...(url !== undefined ? { url: url.trim() } : {}),
    ...(href ? { href } : {}),
  }
}

function normalizeBoardBadLine(payload: unknown): BoardBadLine {
  const record = asRecord(payload)
  const line = pickNumber(record, 'line') ?? 0
  const raw = rawString(pick(record, 'raw')) ?? ''
  const kind = pickString(record, 'kind')
  return {
    line,
    // `index: 0` is omitted by Go's omitempty; absence means 0.
    index: pickNumber(record, 'index') ?? 0,
    raw,
    error: pickString(record, 'error', 'reason', 'message') ?? '',
    ...(kind ? { kind } : {}),
  }
}

export function normalizeBoardRead(payload: unknown, fallbackProjectId = '', fallbackPath = ''): BoardReadResult {
  const record = asRecord(payload)
  const projectId = pickString(record, 'projectId', 'project_id') ?? fallbackProjectId
  const path = pickString(record, 'path') ?? fallbackPath
  return {
    projectId,
    path,
    nodes: listOf(record, 'nodes', 'items', 'list')
      .map(normalizeBoardNode)
      .filter((node): node is BoardNode => Boolean(node)),
    badLines: listOf(record, 'badLines', 'bad_lines', 'bad', 'warnings').map(normalizeBoardBadLine),
    href: pickString(record, 'href') ?? boardDocHref(projectId, path),
  }
}

/** GET /api/v1/projects/{id}/board?path=<relative .board.jsonl path>. */
export async function getBoard(projectId: string, path: string): Promise<BoardReadResult> {
  if (!projectId) throw new Error('projectId is required')
  if (!path) throw new Error('path is required')
  const data = await api.get<unknown>(`/projects/${encodeURIComponent(projectId)}/board`, {
    query: { path },
  })
  return normalizeBoardRead(data, projectId, path)
}

function normalizeBoardEdit(payload: unknown, fallbackProjectId = '', fallbackPath = ''): BoardEditResult {
  const record = asRecord(payload)
  return {
    projectId: pickString(record, 'projectId', 'project_id') ?? fallbackProjectId,
    path: pickString(record, 'path') ?? fallbackPath,
    changed: listOf(record, 'changed', 'nodes', 'items')
      .map(normalizeBoardNode)
      .filter((node): node is BoardNode => Boolean(node)),
  }
}

/**
 * POST /api/v1/projects/{id}/board/ops with body `{path, ops}`. On a rev
 * conflict the Hub answers 409 CONFLICT with `details.actual`; the thrown
 * ApiError keeps `details` intact for the T4 conflict UI.
 */
export async function editBoard(
  projectId: string,
  path: string,
  ops: BoardOp[],
): Promise<BoardEditResult> {
  if (!projectId) throw new Error('projectId is required')
  if (!path) throw new Error('path is required')
  const data = await api.post<unknown>(`/projects/${encodeURIComponent(projectId)}/board/ops`, {
    body: { path, ops },
    timeoutMs: 20_000,
  })
  return normalizeBoardEdit(data, projectId, path)
}

/** Extract `details.actual` from a board CONFLICT ApiError (T4 helper). */
export function boardConflictActual(cause: unknown): BoardNode | undefined {
  if (!(cause instanceof ApiError) || cause.code !== 'CONFLICT') return undefined
  const details = asRecord(cause.details)
  return normalizeBoardNode(pick(details, 'actual'))
}

export function asBoardConflict(node: BoardNode): BoardConflict {
  return { actual: node }
}
