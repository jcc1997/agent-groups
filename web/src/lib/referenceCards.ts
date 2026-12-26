import { asRecord, pickString } from '../api/normalize'

/**
 * Quoted-reference cards (message `data.ref`).
 *
 * Contract v1 (backend PR #67): a text message may carry exactly one reference
 * object. The hub validates the target and the sender's read permission and
 * rewrites it into the canonical shape; the frontend only stores the target
 * identity and never copies the referenced content.
 *
 * - board:     {type:"board", issueId, pageId, blockId?, label?}
 * - knowledge: {type:"knowledge", root:"agent|boss|project", projectId?, agentId?, path, label?}
 * - file:      {type:"file", id, label?}   (image-pool attachment id)
 *
 * Unknown types and malformed payloads are ignored as a card: the message text
 * keeps rendering exactly as before (old messages have no `data.ref` at all).
 */

export interface BoardReference {
  kind: 'board'
  issueId: string
  pageId: string
  blockId?: string
  label?: string
}

export interface KnowledgeReference {
  kind: 'knowledge'
  root: string
  projectId?: string
  agentId?: string
  path: string
  /** Optional whiteboard node anchor from a `/docs/...board.jsonl#nodeId` link. */
  nodeId?: string
  label?: string
}

export interface FileReference {
  kind: 'file'
  id: string
  label?: string
}

export type ReferenceCard = BoardReference | KnowledgeReference | FileReference

function optionalString(record: Record<string, unknown>, ...keys: string[]): string | undefined {
  return pickString(record, ...keys)
}

/** Parse one `data.ref` value. Accepts the canonical object and JSON text. */
export function parseReference(value: unknown): ReferenceCard | undefined {
  let input = value
  if (typeof input === 'string') {
    const text = input.trim()
    if (!text.startsWith('{')) return undefined
    try {
      input = JSON.parse(text) as unknown
    } catch {
      return undefined
    }
  }
  const record = asRecord(input)
  if (!Object.keys(record).length) return undefined
  const type = (pickString(record, 'type') ?? '').toLowerCase()
  const label = optionalString(record, 'label')

  if (type === 'board') {
    const issueId = pickString(record, 'issueId', 'issue_id')
    if (!issueId) return undefined
    return {
      kind: 'board',
      issueId,
      pageId: pickString(record, 'pageId', 'page_id') ?? 'main',
      blockId: optionalString(record, 'blockId', 'block_id'),
      label,
    }
  }

  if (type === 'knowledge') {
    const root = (pickString(record, 'root') ?? '').toLowerCase()
    const path = pickString(record, 'path')
    if (!root || !path) return undefined
    return {
      kind: 'knowledge',
      root,
      projectId: optionalString(record, 'projectId', 'project_id'),
      agentId: optionalString(record, 'agentId', 'agent_id'),
      path,
      nodeId: optionalString(record, 'nodeId', 'node_id'),
      label,
    }
  }

  if (type === 'file') {
    const id = pickString(record, 'id', 'fileId', 'file_id', 'imageId', 'image_id')
    if (!id) return undefined
    return { kind: 'file', id, label }
  }

  return undefined
}

/** Canonical wire payload for sending (view-only fields never leave the UI). */
export function referenceData(card: ReferenceCard): Record<string, unknown> {
  if (card.kind === 'board') {
    return {
      type: 'board',
      issueId: card.issueId,
      pageId: card.pageId,
      ...(card.blockId ? { blockId: card.blockId } : {}),
      ...(card.label ? { label: card.label } : {}),
    }
  }
  if (card.kind === 'knowledge') {
    return {
      type: 'knowledge',
      root: card.root,
      ...(card.projectId ? { projectId: card.projectId } : {}),
      ...(card.agentId ? { agentId: card.agentId } : {}),
      path: card.path,
      ...(card.nodeId ? { nodeId: card.nodeId } : {}),
      ...(card.label ? { label: card.label } : {}),
    }
  }
  return { type: 'file', id: card.id, ...(card.label ? { label: card.label } : {}) }
}

export function referenceTypeLabel(card: ReferenceCard): string {
  if (card.kind === 'board') return '白板'
  if (card.kind === 'knowledge') return '知识库'
  return '文件'
}

/** Icon name from the shared Icon set. */
export function referenceIcon(card: ReferenceCard): string {
  if (card.kind === 'board') return 'board'
  if (card.kind === 'knowledge') return 'book'
  return 'file'
}

export function knowledgeRootLabel(root: string): string {
  if (root === 'project') return '项目知识库'
  if (root === 'boss') return '老板知识库'
  if (root === 'agent') return 'Agent 知识库'
  return '知识库'
}

export function referenceTitle(card: ReferenceCard): string {
  if (card.label) return card.label
  if (card.kind === 'board') return `白板 · ${card.pageId}`
  if (card.kind === 'knowledge') return card.path.split('/').filter(Boolean).pop() || card.path
  return card.id
}

export function referenceSummary(card: ReferenceCard): string {
  if (card.kind === 'board') {
    return [`issue ${card.issueId}`, `页 ${card.pageId}`, card.blockId ? `块 ${card.blockId}` : '']
      .filter(Boolean)
      .join(' · ')
  }
  if (card.kind === 'knowledge') return `${knowledgeRootLabel(card.root)} · ${card.path}`
  return `附件 · ${card.id}`
}

/** Board route (the issue page opens its read-only whiteboard). */
export function boardReferenceTarget(
  card: BoardReference,
  projectId: string,
): { path: string; query: Record<string, string> } {
  const query: Record<string, string> = { view: 'board', page: card.pageId }
  if (card.blockId) query.block = card.blockId
  return {
    path: `/projects/${encodeURIComponent(projectId)}/issues/${encodeURIComponent(card.issueId)}`,
    query,
  }
}

/** Knowledge route; only the project root has a reader in this web app. */
export function knowledgeReferencePath(card: KnowledgeReference): string | undefined {
  if (card.root !== 'project' || !card.projectId) return undefined
  const filePath = card.path
    .split('/')
    .filter(Boolean)
    .map(encodeURIComponent)
    .join('/')
  const hash = card.nodeId ? `#${encodeURIComponent(card.nodeId)}` : ''
  return `/projects/${encodeURIComponent(card.projectId)}/docs/${filePath}${hash}`
}

/** Attachment download URL (fetched with the bearer token, never a bare link). */
export function fileReferenceUrl(card: FileReference): string {
  return `/api/v1/images/${encodeURIComponent(card.id)}`
}

function splitLink(
  value: string,
): { path: string; query: URLSearchParams; hash: string } | null {
  const text = value.trim()
  if (!text) return null
  if (/^https?:\/\//i.test(text)) {
    try {
      const url = new URL(text)
      if (typeof location === 'undefined' || url.origin !== location.origin) return null
      return { path: url.pathname, query: url.searchParams, hash: url.hash }
    } catch {
      return null
    }
  }
  if (!text.startsWith('/') || text.startsWith('//')) return null
  try {
    const url = new URL(text, 'http://hub.local')
    return { path: url.pathname, query: url.searchParams, hash: url.hash }
  } catch {
    return null
  }
}

function decodeLinkHash(hash: string): string {
  const raw = hash.replace(/^#/, '')
  if (!raw) return ''
  try {
    return decodeURIComponent(raw)
  } catch {
    return raw
  }
}

/**
 * Recognize an internal link pasted into the composer and turn it into the
 * matching reference card. This is the minimal send entry: quote an existing
 * object by its link instead of building a new search UI.
 *
 * Supported:
 * - /projects/{projectId}/issues/{issueId}?view=board[&page=&block=]
 * - /projects/{projectId}/board/{issueId} (legacy board link)
 * - /projects/{projectId}/docs/{path}
 * - /projects/{projectId}/knowledge/{path} (legacy knowledge link)
 * - /api/v1/images/{id}
 */
export function parseReferenceLink(value: string): ReferenceCard | undefined {
  const split = splitLink(value)
  if (!split) return undefined
  let segments: string[]
  try {
    segments = split.path.split('/').filter(Boolean).map((segment) => decodeURIComponent(segment))
  } catch {
    return undefined
  }

  if (
    segments.length === 4 &&
    segments[0] === 'api' &&
    segments[1] === 'v1' &&
    segments[2] === 'images' &&
    segments[3]
  ) {
    return { kind: 'file', id: segments[3] }
  }

  if (segments[0] !== 'projects' || !segments[1]) return undefined
  const projectId = segments[1]

  if ((segments[2] === 'docs' || segments[2] === 'knowledge') && segments.length >= 4) {
    const nodeId = segments[2] === 'docs' ? decodeLinkHash(split.hash) : ''
    return {
      kind: 'knowledge',
      root: 'project',
      projectId,
      path: segments.slice(3).join('/'),
      ...(nodeId ? { nodeId } : {}),
    }
  }

  const issueId = segments[2] === 'issues' || segments[2] === 'board' ? segments[3] : ''
  if (!issueId) return undefined
  // A plain issue link is not a board reference; require the board view
  // (the legacy /board/ path always is one).
  if (segments[2] === 'issues' && split.query.get('view') !== 'board') return undefined
  return {
    kind: 'board',
    issueId,
    pageId: split.query.get('page') || 'main',
    blockId: split.query.get('block') || undefined,
  }
}
