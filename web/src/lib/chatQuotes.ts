import type { BoardNode } from '../api/types'

/**
 * Shared "quote to chat" payload from the project document page.
 *
 * Issue 7 (CoS Chat dock) consumes these through `useChatQuoteStore()`:
 * watch `pending` or call `consumeQuote()` to insert `text` and the canonical
 * node link (`url`) into the shared chat composer/draft. The payload keeps
 * the source identity (`projectId` / `path` / `nodeId`) so the chat side can
 * open the exact whiteboard node instead of only rendering a generic card.
 */
export interface ChatQuote {
  id: string
  source: 'board'
  projectId: string
  path: string
  nodeId: string
  nodeType: string
  /** Selected text when present, otherwise the node's original readable text. */
  text: string
  /** Canonical relative node link: /projects/{id}/docs/{path}#{nodeId}. */
  url: string
  selected: boolean
  createdAt: number
}

export interface QueueChatQuoteInput {
  source?: 'board'
  projectId: string
  path: string
  nodeId: string
  nodeType?: string
  text: string
  url: string
  selected?: boolean
}

export interface QueueBoardQuoteInput {
  projectId: string
  path: string
  node: BoardNode
  selectedText?: string
}

function encodeDocPath(path: string): string {
  return (path ?? '')
    .split('/')
    .filter(Boolean)
    .map((segment) => encodeURIComponent(segment))
    .join('/')
}

/** Canonical whiteboard node link with every path segment and node id encoded. */
export function encodeBoardNodeUrl(projectId: string, path: string, nodeId: string): string {
  const encodedProject = encodeURIComponent(projectId ?? '')
  const encodedPath = encodeDocPath(path)
  const encodedNode = encodeURIComponent(nodeId ?? '')
  return `/projects/${encodedProject}/docs/${encodedPath}#${encodedNode}`
}

/**
 * Readable quote text for a node. A non-empty text selection wins; otherwise
 * markdown/mermaid use their source text and link/image use their URL.
 */
export function boardNodeQuoteText(node: BoardNode, selectedText?: string): string {
  const selected = (selectedText ?? '').trim()
  if (selected) return selected
  const isUrlNode = node.type === 'image' || node.type === 'link'
  const original = isUrlNode ? (node.url ?? '') : (node.text ?? '')
  return original || node.id
}
