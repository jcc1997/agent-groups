import { api, ApiError } from './client'
import { asNumber, asRecord, asString, listOf, pick, pickNumber, pickString } from './normalize'
import type {
  Board,
  BoardBadLine,
  BoardBlock,
  BoardConflict,
  BoardEditResult,
  BoardNode,
  BoardOp,
  BoardPage,
  BoardReadResult,
  BoardWarning,
} from './types'

/* ---------------------- legacy issue board (meetings) -------------------- */

function normalizeBlock(payload: unknown, index: number): BoardBlock {
  const record = asRecord(payload)
  return {
    id: pickString(record, 'id', 'blockId', 'block_id') ?? `b_${index}`,
    text: pickString(record, 'text', 'content') ?? '',
    index: pickNumber(record, 'index', 'order') ?? index,
  }
}

function normalizePage(payload: unknown): BoardPage {
  const record = asRecord(payload)
  return {
    pageId: pickString(record, 'pageId', 'page_id', 'id') ?? 'page',
    title: pickString(record, 'title', 'name') ?? '未命名页',
    path: pickString(record, 'path') ?? '',
    updatedAt: pickString(record, 'updatedAt', 'updated_at'),
    blocks: listOf(record, 'blocks')
      .map((block, index) => normalizeBlock(block, index))
      .sort((a, b) => a.index - b.index),
  }
}

function normalizeWarning(payload: unknown): BoardWarning {
  const record = asRecord(payload)
  return {
    kind: pickString(record, 'kind', 'type') ?? 'warning',
    pageId: pickString(record, 'pageId', 'page_id'),
    blockId: pickString(record, 'blockId', 'block_id'),
    targetPageId: pickString(record, 'targetPageId', 'target_page_id'),
    targetBlockId: pickString(record, 'targetBlockId', 'target_block_id'),
    message: pickString(record, 'message', 'hint'),
  }
}

/**
 * Legacy issue-board read used only by the old meeting room UI (issue 9
 * removes it). New document pages must use `getBoard(projectId, path)`.
 */
export async function getLegacyBoard(issueId: string): Promise<Board> {
  const data = asRecord(await api.get<unknown>(`/boards/${encodeURIComponent(issueId)}`))
  return {
    issueId: pickString(data, 'issueId', 'issue_id') ?? issueId,
    readOnly: pick(data, 'readOnly', 'read_only') !== false,
    pages: listOf(data, 'pages').map(normalizePage).sort((a, b) => a.pageId.localeCompare(b.pageId)),
    warnings: listOf(data, 'warnings').map(normalizeWarning),
  }
}

/** `((pageId#blockId))` cross-page references used by legacy board blocks. */
export interface BoardRef {
  raw: string
  pageId: string
  blockId: string
}

export function parseBoardRefs(text: string): Array<{ text: string } | { ref: BoardRef }> {
  const parts: Array<{ text: string } | { ref: BoardRef }> = []
  const pattern = /\(\(([A-Za-z0-9_-]+)#([A-Za-z0-9_-]+)\)\)/g
  let cursor = 0
  for (const match of text.matchAll(pattern)) {
    const start = match.index ?? 0
    if (start > cursor) parts.push({ text: text.slice(cursor, start) })
    parts.push({ ref: { raw: match[0], pageId: match[1], blockId: match[2] } })
    cursor = start + match[0].length
  }
  if (cursor < text.length) parts.push({ text: text.slice(cursor) })
  return parts.length ? parts : [{ text }]
}

export function blockText(block: BoardBlock): string {
  return asString(block.text) ?? ''
}

export function blockNumber(index: number): number {
  return asNumber(index) ?? 0
}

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
