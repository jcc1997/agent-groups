/**
 * Resolve `@name` mention targets for the shared Markdown renderer.
 *
 * Priority:
 * 1. `message.mentions` agent ids — look each id up in the current agent list
 *    (or CoS) to build its name → id mapping first, so duplicate/renamed names
 *    resolve to the agent the message actually mentioned.
 * 2. All known agents' current names (including CoS) as a fallback.
 * Unknown names are left as plain text by the matcher.
 */
export interface MentionTarget {
  name: string
  agentId: string
  /**
   * Whether the target has a routable page (Leader / CoS). Niuma and other
   * agents without a page still render as @name chips, but never navigate.
   * Omitted defaults to navigable for legacy callers.
   */
  navigable?: boolean
}

export interface MentionAgentRef {
  id?: string
  name?: string
  role?: string
}

/** Roles that have a real page reachable from a mention chip. */
function isNavigableRole(role: unknown): boolean {
  const value = clean(role).toLowerCase()
  return value === 'leader' || value === 'cos'
}

export interface MentionDirectoryInput {
  /** Message `mentions` array (agent ids), highest priority. */
  mentions?: readonly string[] | null
  /** Current agents store list (leader / niuma / cos entries). */
  agents?: readonly MentionAgentRef[] | null
  /** Current CoS store agent, when loaded. */
  cos?: MentionAgentRef | null
}

function clean(value: unknown): string {
  return typeof value === 'string' ? value.trim() : ''
}

export function buildMentionTargets(input: MentionDirectoryInput): MentionTarget[] {
  const known: MentionTarget[] = []
  const seenIds = new Set<string>()
  for (const agent of input.agents ?? []) {
    const id = clean(agent?.id)
    const name = clean(agent?.name)
    if (!id || !name || seenIds.has(id)) continue
    seenIds.add(id)
    known.push({ name, agentId: id, navigable: isNavigableRole(agent?.role) })
  }
  const cosId = clean(input.cos?.id)
  const cosName = clean(input.cos?.name)
  if (cosId && cosName && !seenIds.has(cosId)) {
    seenIds.add(cosId)
    known.push({ name: cosName, agentId: cosId, navigable: true })
  }

  const targets: MentionTarget[] = []
  const seenNames = new Set<string>()
  const add = (entry: MentionTarget | undefined): void => {
    if (!entry) return
    const key = entry.name.toLowerCase()
    if (seenNames.has(key)) return
    seenNames.add(key)
    targets.push(entry)
  }

  for (const rawId of input.mentions ?? []) {
    const id = clean(rawId)
    if (!id) continue
    add(known.find((entry) => entry.agentId === id))
  }
  for (const entry of known) add(entry)

  // Longest name first so `@小周周` wins over `@小周`.
  targets.sort((a, b) => b.name.length - a.name.length)
  return targets
}

export function isMentionBoundaryChar(char: string | undefined): boolean {
  if (!char) return true
  return !/[\p{L}\p{N}_]/u.test(char)
}

export type MentionTextPiece =
  | string
  | { label: string; agentId: string; navigable?: boolean }

/**
 * Split one Markdown text token into plain strings and mention matches.
 * Matching is case-insensitive for Latin names and requires a boundary after
 * the name so `@小周周` does not match `@小周`.
 */
export function splitMentionText(
  text: string,
  targets: readonly MentionTarget[],
): MentionTextPiece[] {
  if (!text || !text.includes('@') || !targets.length) return [text]
  const pieces: MentionTextPiece[] = []
  let cursor = 0
  let searchFrom = 0
  while (searchFrom < text.length) {
    const at = text.indexOf('@', searchFrom)
    if (at < 0) break
    let matched: MentionTarget | undefined
    for (const target of targets) {
      const name = target.name
      if (!name) continue
      const end = at + 1 + name.length
      if (end > text.length) continue
      if (text.slice(at + 1, end).toLowerCase() !== name.toLowerCase()) continue
      if (!isMentionBoundaryChar(text[end])) continue
      matched = target
      break
    }
    if (!matched) {
      searchFrom = at + 1
      continue
    }
    const end = at + 1 + matched.name.length
    if (at > cursor) pieces.push(text.slice(cursor, at))
    pieces.push({
      label: text.slice(at, end),
      agentId: matched.agentId,
      navigable: matched.navigable !== false,
    })
    cursor = end
    searchFrom = end
  }
  if (!pieces.length) return [text]
  if (cursor < text.length) pieces.push(text.slice(cursor))
  return pieces
}
