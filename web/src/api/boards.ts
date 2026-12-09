import { api } from './client'
import { asNumber, asRecord, asString, listOf, pick, pickNumber, pickString } from './normalize'
import type { Board, BoardBlock, BoardPage, BoardWarning } from './types'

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

export async function getBoard(requirementId: string): Promise<Board> {
  const data = asRecord(await api.get<unknown>(`/boards/${encodeURIComponent(requirementId)}`))
  return {
    requirementId: pickString(data, 'requirementId', 'requirement_id') ?? requirementId,
    readOnly: pick(data, 'readOnly', 'read_only') !== false,
    pages: listOf(data, 'pages').map(normalizePage).sort((a, b) => a.pageId.localeCompare(b.pageId)),
    warnings: listOf(data, 'warnings').map(normalizeWarning),
  }
}

/** `((pageId#blockId))` cross-page references used by board blocks (D3). */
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
