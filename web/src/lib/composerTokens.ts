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

export type ComposerTriggerKind = 'mention' | 'skill'

export interface ComposerTriggerState {
  kind: ComposerTriggerKind
  /** Text typed after the trigger prefix, e.g. "sec" for "@sec". */
  query: string
  /** Exact trailing text replaced when a candidate is picked. */
  raw: string
}

/** One row in the shared candidate popover (mentions and skills use the same shape). */
export interface ComposerCandidate {
  key: string
  /** Strong primary text: a person's name, a skill slug, or a board block label. */
  name: string
  description?: string
  token: ComposerToken
}

/**
 * Detect a pending trigger at the end of the composer text.
 * Mentions keep the existing trailing "@query" rule. Skills open from "/" or
 * the explicit "/skill" prefix at the start of the input or after whitespace,
 * so paths and URLs typed mid-word do not open the picker.
 */
export function parseComposerTrigger(text: string): ComposerTriggerState | null {
  const mention = text.match(/@([^\s@]*)$/)
  if (mention) return { kind: 'mention', query: mention[1], raw: mention[0] }
  const skill = text.match(/(?:^|[\s\u00a0])(\/(?:skill(?:\s+|$))?[^\s/]*)$/)
  if (skill) {
    const raw = skill[1]
    const command = raw.match(/^\/skill(?:\s+|$)/)
    return { kind: 'skill', query: command ? raw.slice(command[0].length) : raw.slice(1), raw }
  }
  return null
}

/** Generic serialization contract shared by mentions, page nodes, skills. */
export function tokenText(token: ComposerToken): string {
  // Skills read as a labelled tag (`skill: chat-requirements`) instead of a
  // bare `/slug` that looks like a slash command; the token id stays the slug.
  return token.type === 'skill' ? `skill: ${token.label}` : `@${token.label}`
}

export function createTokenElement(token: ComposerToken): HTMLElement {
  const span = document.createElement('span')
  span.className = `composer-token composer-token--${token.type}`
  span.contentEditable = 'false'
  span.dataset.testid = 'composer-candidate-token'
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
