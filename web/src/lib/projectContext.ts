/**
 * CoS conversation project context (#102).
 *
 * Sends now carry the project as structured message data (`projectId` /
 * `projectName`); older #63 messages had a `{project: <name>} ` prefix glued
 * onto the text. `parseProjectPrefix` extracts that legacy prefix so the chat
 * can render both shapes the same way (T2); `projectContextOf` resolves either
 * source for one message.
 */
export interface ParsedProjectPrefix {
  /** Project name from the legacy `{project: <name>}` prefix. */
  name: string
  /** Message text with the prefix (and its trailing space) removed. */
  rest: string
}

export interface ProjectContext {
  /** Project id when the message carried structured data. */
  id?: string
  /** Project display name. */
  name: string
  /** Message text with any legacy `{project: …}` prefix removed. */
  rest: string
}

// Legacy #63 prefix: `{project: <name>} ` at the very start of the text.
const PROJECT_PREFIX_RE = /^\s*\{project:\s*([^{}]+?)\s*\}\s*/i

/** Parse the legacy `{project: <name>} ` prefix from a message text. */
export function parseProjectPrefix(text: string): ParsedProjectPrefix | null {
  const value = text ?? ''
  const match = PROJECT_PREFIX_RE.exec(value)
  if (!match) return null
  const name = (match[1] ?? '').trim()
  if (!name) return null
  return { name, rest: value.slice(match[0].length) }
}

/**
 * Project context of one message: structured `data.projectId/projectName`
 * first (current sends), legacy `{project: …}` prefix second (old history).
 */
export function projectContextOf(
  text: string,
  data?: Record<string, unknown> | null,
): ProjectContext | null {
  const rawId = data?.projectId
  const rawName = data?.projectName
  const id = typeof rawId === 'string' ? rawId.trim() : ''
  const name = typeof rawName === 'string' ? rawName.trim() : ''
  if (id || name) return { ...(id ? { id } : {}), name: name || id, rest: text ?? '' }
  const legacy = parseProjectPrefix(text ?? '')
  if (!legacy) return null
  return { name: legacy.name, rest: legacy.rest }
}
