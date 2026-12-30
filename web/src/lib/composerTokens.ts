export interface ComposerToken {
  type: string
  id: string
  label: string
  description?: string
}

export interface ComposerTokenSource {
  type: string
  label?: string
  /** Prefix that opens this source, e.g. '#' for person references. Defaults to '@' for mentions. */
  trigger?: string
  items: ComposerToken[]
}

export type ComposerTriggerKind = 'mention' | 'person-ref' | 'skill'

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
 * Mentions keep the existing trailing "@query" rule. Person references use
 * "#query" at the start of the input or after whitespace, so URL anchors and
 * mid-word "#" stay plain text. Skills open from "$query" at the start of the
 * input or after whitespace; "/" is reserved for commands such as /compact.
 * An ordinary "$" (money, mid-word, URLs/paths) never opens the picker: the
 * query must be empty or a skill-slug prefix.
 */
export function parseComposerTrigger(text: string): ComposerTriggerState | null {
  const mention = text.match(/@([^\s@]*)$/)
  if (mention) return { kind: 'mention', query: mention[1], raw: mention[0] }
  const personRef = text.match(/(?:^|[\s\u00a0])(#([^\s#]*))$/)
  if (personRef) return { kind: 'person-ref', query: personRef[2], raw: personRef[1] }
  const skill = text.match(/(?:^|[\s\u00a0])(\$([^\s$]*))$/)
  if (skill) {
    const query = skill[2]
    // Ordinary "$" (money like $5/$USD, mid-word a$b, URL/path segments) must
    // not open the skill picker: only an empty query or a skill-slug prefix.
    if (SKILL_QUERY_PREFIX.test(query)) return { kind: 'skill', query, raw: skill[1] }
    return null
  }
  return null
}

/** Empty, or a skill-slug prefix: lowercase letter first, then [a-z0-9-]. */
const SKILL_QUERY_PREFIX = /^$|^[a-z][a-z0-9-]*$/

/**
 * Detect a trailing legacy `/skill` command form (e.g. "/skill" or
 * "/skill grill") so the composer can nudge the user that skill triggering
 * moved to "$". Ordinary "/" commands such as "/compact" are unaffected.
 */
export function hasLegacySkillCommand(text: string): boolean {
  return /(?:^|[\s\u00a0])\/skill(?:\s[^\s]*)?$/.test(text)
}

/**
 * Detect a trailing legacy "/<slug>" naming a known skill (e.g.
 * "/grill-requirements"). Unknown slash commands such as "/compact" return
 * false so they are never mistaken for a legacy skill trigger.
 */
export function hasLegacySkillSlug(text: string, skillIds: string[]): boolean {
  const match = text.match(/(?:^|[\s\u00a0])\/([a-z0-9][a-z0-9-]*)$/)
  if (!match) return false
  if (match[1] === 'compact') return false
  return skillIds.includes(match[1])
}

/** Generic serialization contract shared by mentions, page nodes, skills. */
export function tokenText(token: ComposerToken): string {
  // Skills read as a labelled tag (`skill: chat-requirements`) instead of a
  // bare `$slug` trigger; the token id stays the slug.
  if (token.type === 'skill') return `skill: ${token.label}`
  // Person references read as `#小周`: a plain-text name for CoS to read, not
  // an @mention (no notification is delivered).
  if (token.type === 'person-ref') return `#${token.label}`
  return `@${token.label}`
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

export interface PersonRefAgent {
  id: string
  name: string
  role: string
  roleTemplate?: string
  statusRaw?: string
}

/**
 * Build the `#` person-reference source from the team agents (Leaders and
 * Niumas only): excludes CoS itself, Boss and archived agents, labels each
 * item with the agent name and describes its real role.
 */
export function buildPersonRefSource(
  agents: PersonRefAgent[],
  options: { excludeIds?: (string | undefined | null)[] } = {},
): ComposerTokenSource {
  const excluded = new Set<string>(['boss'])
  for (const id of options.excludeIds ?? []) if (id) excluded.add(id)
  const items: ComposerToken[] = []
  const seen = new Set<string>()
  for (const agent of agents) {
    const role = (agent.role || '').toLowerCase()
    if (role !== 'leader' && role !== 'niuma') continue
    if (!agent.id || !agent.name || excluded.has(agent.id) || seen.has(agent.id)) continue
    if ((agent.statusRaw || '').toLowerCase() === 'archived') continue
    seen.add(agent.id)
    const description =
      role === 'leader' ? 'Leader' : `niuma · ${agent.roleTemplate || '通用'}`
    items.push({ type: 'person-ref', id: agent.id, label: agent.name, description })
  }
  items.sort((a, b) => a.label.localeCompare(b.label, 'zh'))
  return { type: 'person-ref', trigger: '#', label: '成员', items }
}
