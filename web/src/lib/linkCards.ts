/**
 * Recognize Hub-internal links shown in chat as link cards.
 *
 * Supported:
 * - /projects/{projectId}/issues/{issueId}[#task-{taskId}]
 * - /projects/{projectId}/docs/{path...}
 *
 * Relative paths, same-origin absolute URLs (any origin; only pathname/hash
 * are used for internal targets) and query strings are handled. Anything else
 * falls back to a safe external link or a non-clickable card.
 */

export type LinkTarget =
  | { kind: 'issue'; projectId: string; issueId: string; path: string }
  | { kind: 'task'; projectId: string; issueId: string; taskId: string; path: string }
  | { kind: 'doc'; projectId: string; docPath: string; nodeId?: string; route: string }
  | { kind: 'external'; href: string; label: string }
  | { kind: 'unsafe'; raw: string }

function decodePart(value: string): string {
  try {
    return decodeURIComponent(value)
  } catch {
    return value
  }
}

function encodePath(path: string): string {
  return path
    .split('/')
    .filter(Boolean)
    .map((segment) => encodeURIComponent(segment))
    .join('/')
}

function safeHref(raw: string): string | null {
  const value = raw.trim()
  if (!value) return null
  if (/^(https?:\/\/|mailto:)/i.test(value)) return value
  if (value.startsWith('#') && value.length > 1) return value
  if (value.startsWith('/') && !value.startsWith('//')) return value
  return null
}

function externalLabel(raw: string): string {
  if (/^https?:\/\//i.test(raw)) {
    try {
      const parsed = new URL(raw)
      return `${parsed.host}${parsed.pathname}${parsed.search}`
    } catch {
      return raw
    }
  }
  return raw
}

export function parseLinkTarget(rawUrl: string): LinkTarget {
  const raw = (rawUrl ?? '').trim()
  if (!raw) return { kind: 'unsafe', raw: '' }

  let pathname = ''
  let hash = ''
  let fallbackHref: string | null = null

  if (/^https?:\/\//i.test(raw)) {
    try {
      const parsed = new URL(raw)
      pathname = parsed.pathname
      hash = parsed.hash
    } catch {
      return { kind: 'unsafe', raw }
    }
    fallbackHref = raw
  } else if (raw.startsWith('//')) {
    return { kind: 'unsafe', raw }
  } else if (raw.startsWith('/')) {
    try {
      const parsed = new URL(raw, 'http://hub.local')
      pathname = parsed.pathname
      hash = parsed.hash
    } catch {
      return { kind: 'unsafe', raw }
    }
    fallbackHref = raw
  } else if (/^mailto:/i.test(raw)) {
    return { kind: 'external', href: raw, label: raw }
  } else if (/^[a-z][a-z0-9+.-]*:/i.test(raw) || raw.startsWith('#')) {
    return { kind: 'unsafe', raw }
  } else {
    return { kind: 'unsafe', raw }
  }

  const segments = pathname.split('/').filter(Boolean).map(decodePart)
  if (segments[0] === 'projects' && segments[1]) {
    const projectId = segments[1]
    if (segments[2] === 'issues' && segments.length === 4 && segments[3]) {
      const issueId = segments[3]
      const hashValue = decodePart(hash.replace(/^#/, ''))
      const taskMatch = /^task-(.+)$/.exec(hashValue)
      if (taskMatch?.[1]) {
        const taskId = taskMatch[1]
        return {
          kind: 'task',
          projectId,
          issueId,
          taskId,
          path: `/projects/${encodeURIComponent(projectId)}/issues/${encodeURIComponent(issueId)}#task-${encodeURIComponent(taskId)}`,
        }
      }
      return {
        kind: 'issue',
        projectId,
        issueId,
        path: `/projects/${encodeURIComponent(projectId)}/issues/${encodeURIComponent(issueId)}`,
      }
    }
    if (segments[2] === 'docs' && segments.length >= 4) {
      const docPath = segments.slice(3).join('/')
      if (docPath) {
        const rawHash = hash.replace(/^#/, '')
        const nodeId = rawHash ? decodePart(rawHash) : ''
        const fragment = nodeId ? `#${encodeURIComponent(nodeId)}` : ''
        return {
          kind: 'doc',
          projectId,
          docPath,
          ...(nodeId ? { nodeId } : {}),
          route: `/projects/${encodeURIComponent(projectId)}/docs/${encodePath(docPath)}${fragment}`,
        }
      }
    }
  }

  if (fallbackHref) {
    const href = safeHref(fallbackHref)
    if (href) return { kind: 'external', href, label: externalLabel(fallbackHref) }
  }
  return { kind: 'unsafe', raw }
}

/** `#11` format for fallback labels when no title is known yet. */
export function formatIssueRef(id: string): string {
  const digits = /(\d+)$/.exec(id)
  return digits ? `#${digits[1]}` : `#${id}`
}

/**
 * Human label for a doc path: basename without a known document extension
 * (`.md` / `.markdown` / `.board.jsonl`). `prd.board.jsonl` → `prd`.
 */
export function docTitleFromPath(path: string): string {
  const name = path.split('/').filter(Boolean).pop() ?? path
  const markdown = name.replace(/\.(md|markdown)$/i, '')
  if (markdown !== name) return markdown || path
  const board = name.replace(/\.board\.jsonl$/i, '')
  return board || path
}
