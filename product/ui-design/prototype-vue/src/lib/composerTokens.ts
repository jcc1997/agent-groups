export interface ComposerToken {
  type: string
  id: string
  label: string
  description?: string
}

export interface ComposerTokenSource {
  type: string
  label?: string
  trigger?: string
  items: ComposerToken[]
}

/** Generic serialization contract shared by mentions, page nodes, etc. */
export function tokenText(token: ComposerToken): string {
  return `@${token.label}`
}

export function createTokenElement(token: ComposerToken): HTMLElement {
  const span = document.createElement('span')
  span.className = `composer-token composer-token--${token.type}`
  span.contentEditable = 'false'
  span.dataset.tokenType = token.type
  span.dataset.tokenId = token.id
  span.dataset.tokenLabel = token.label
  span.textContent = `${tokenText(token)} `
  return span
}

export function readTokens(editor: HTMLElement | null): ComposerToken[] {
  if (!editor) return []
  return [...editor.querySelectorAll<HTMLElement>('[data-token-id]')].map((node) => ({
    type: node.dataset.tokenType || 'mention',
    id: node.dataset.tokenId || '',
    label: node.dataset.tokenLabel || '',
  }))
}

export interface ParsedBoardReference {
  pageId: string
  blockId: string
}

/** Parse [[白板#page#^block]] into the same id format used by page tokens. */
export function parseBoardReference(value: string): ParsedBoardReference | null {
  const match = value.trim().match(/^\[\[白板#([^#\]]+)#\^([^\]]+)\]\]$/)
  if (!match) return null
  return { pageId: match[1], blockId: match[2] }
}

export function boardReferenceId(ref: ParsedBoardReference): string {
  return `${ref.pageId}#^${ref.blockId}`
}
