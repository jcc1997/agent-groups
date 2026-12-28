import { formatIssueRef } from './linkCards'

/**
 * Page-context identity and readable labels (PRD 4.9 / §6.2 CoS Chat).
 *
 * `viewId` lives only in memory for one page instance. Copying a tab or
 * reloading creates a new page instance, so the store deliberately never
 * persists it in sessionStorage/localStorage.
 */
export const VIEW_ID_MAX_LENGTH = 128
export const VIEW_ID_PATTERN = /^[A-Za-z0-9_.:-]{1,128}$/

let fallbackCounter = 0

export function isValidViewId(value: unknown): value is string {
  return typeof value === 'string' && value.length > 0 && value.length <= VIEW_ID_MAX_LENGTH && VIEW_ID_PATTERN.test(value)
}

/** Generate one fresh, valid view id (cryptographic UUID/bytes where available). */
export function createViewId(): string {
  let candidate = ''
  try {
    const cryptoObject = (globalThis as { crypto?: Crypto }).crypto
    if (cryptoObject?.randomUUID) {
      candidate = cryptoObject.randomUUID()
    } else if (cryptoObject?.getRandomValues) {
      const bytes = new Uint8Array(16)
      cryptoObject.getRandomValues(bytes)
      candidate = Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('')
    }
  } catch {
    candidate = ''
  }
  if (!candidate) {
    fallbackCounter += 1
    candidate = `v-${Date.now().toString(36)}-${fallbackCounter.toString(36)}-${Math.random().toString(36).slice(2, 12)}`
  }
  candidate = candidate.replace(/[^A-Za-z0-9_.:-]/g, '-').slice(0, VIEW_ID_MAX_LENGTH)
  if (!isValidViewId(candidate)) candidate = `v-${Date.now().toString(36)}-${(fallbackCounter += 1).toString(36)}`
  return candidate
}

/** Keep only a Hub-internal route path (never an `/api/...` endpoint). */
export function normalizeViewUrl(raw: string | null | undefined): string {
  const value = (raw ?? '').trim()
  if (!value) return '/'
  if (value.startsWith('/') && !value.startsWith('//') && !value.startsWith('/api/') && value !== '/api') {
    return value
  }
  try {
    const parsed = new URL(value, 'http://hub.local')
    if (parsed.pathname.startsWith('/') && !parsed.pathname.startsWith('/api/') && parsed.pathname !== '/api') {
      return `${parsed.pathname}${parsed.search}${parsed.hash}`
    }
  } catch {
    // Malformed URL: safe fallback below.
  }
  return '/'
}

export interface PageContextRouteLike {
  name?: string | symbol | null
  path?: string
  fullPath?: string
  params?: Record<string, string | string[] | undefined>
}

export interface PageLabelSources {
  issueTitle?: (projectId: string, issueId: string) => string | undefined
  projectName?: (projectId: string) => string | undefined
  roomTitle?: (roomId: string) => string | undefined
  agentName?: (agentId: string) => string | undefined
  docTitle?: (path: string) => string | undefined
}

function decodePart(value: string): string {
  try {
    return decodeURIComponent(value)
  } catch {
    return value
  }
}

function paramValue(route: PageContextRouteLike, ...keys: string[]): string {
  for (const key of keys) {
    const raw = route.params?.[key]
    if (Array.isArray(raw)) {
      const joined = raw.filter(Boolean).map(decodePart).join('/')
      if (joined) return joined
    } else if (typeof raw === 'string' && raw) {
      return raw
    }
  }
  return ''
}

function pathOfRoute(route: PageContextRouteLike): string {
  if (route.path) return route.path
  const full = route.fullPath ?? ''
  return full.split(/[?#]/)[0] || '/'
}

function fallbackPathLabel(path: string): string {
  const rawPath = (path || '').split(/[?#]/)[0] || ''
  const segments = rawPath.split('/').filter(Boolean).map(decodePart)
  const last = segments.at(-1)?.trim()
  return last || '页面'
}

/**
 * Resolve a readable page label from route params + already-loaded stores,
 * degrading to a readable path segment when data is missing (PRD 4.9).
 */
export function pageLabelForRoute(
  route: PageContextRouteLike | null | undefined,
  sources: PageLabelSources = {},
): string {
  if (!route) return '页面'
  const name = typeof route.name === 'string' ? route.name : ''
  switch (name) {
    case 'setup':
      return '初始化'
    case 'projects':
      return '项目'
    case 'project': {
      const projectId = paramValue(route, 'id', 'projectId')
      return sources.projectName?.(projectId)?.trim() || '项目'
    }
    case 'project-issue': {
      const projectId = paramValue(route, 'id', 'projectId')
      const issueId = paramValue(route, 'issueId', 'issue')
      if (!issueId) return fallbackPathLabel(pathOfRoute(route))
      const ref = formatIssueRef(issueId)
      const title = sources.issueTitle?.(projectId, issueId)?.trim()
      if (!title) return ref
      return title.startsWith(ref) ? title : `${ref} ${title}`
    }
    case 'project-playbook':
      return 'Playbook'
    case 'project-knowledge':
      return '文档'
    case 'project-settings':
      return '项目设置'
    case 'leader-config': {
      const agentId = paramValue(route, 'agent', 'leaderId')
      return sources.agentName?.(agentId)?.trim() || 'Leader 配置'
    }
    case 'leaders':
      return '房间'
    case 'leader': {
      const roomId = paramValue(route, 'room', 'roomId', 'leaderId')
      return sources.roomTitle?.(roomId)?.trim() || '房间'
    }
    case 'settings':
      return '设置'
    case 'not-found': {
      const notFoundPath = pathOfRoute(route)
      return /^\/(?:404)?$/.test(notFoundPath) ? '没有这一页' : fallbackPathLabel(notFoundPath)
    }
    default:
      break
  }
  const path = pathOfRoute(route)
  // No route name (e.g. a raw "当时在看" URL): recognize the stable Hub paths
  // so the same helper labels both current and historical contexts.
  const docs = /^\/projects\/([^/]+)\/docs(?:\/(.*))?$/.exec(path)
  if (docs) return '文档'
  const playbook = /^\/projects\/([^/]+)\/playbook\/?$/.exec(path)
  if (playbook) return 'Playbook'
  const issue = /^\/projects\/([^/]+)\/issues\/([^/]+)\/?$/.exec(path)
  if (issue) {
    const projectId = decodePart(issue[1]!)
    const issueId = decodePart(issue[2]!)
    const ref = formatIssueRef(issueId)
    const title = sources.issueTitle?.(projectId, issueId)?.trim()
    return title ? (title.startsWith(ref) ? title : `${ref} ${title}`) : ref
  }
  const issueList = /^\/projects\/([^/]+)\/issues\/?$/.exec(path)
  if (issueList) {
    return sources.projectName?.(decodePart(issueList[1]!))?.trim() || '项目'
  }
  const settings = /^\/settings(?:\/|$)/.exec(path)
  if (settings) return '设置'
  const room = /^\/rooms\/([^/]+)\/?$/.exec(path)
  if (room) {
    const roomId = decodePart(room[1]!)
    return sources.roomTitle?.(roomId)?.trim() || '房间'
  }
  if (/^\/rooms\/?$/.test(path)) return '房间'
  const agent = /^\/agents\/([^/]+)\/?$/.exec(path)
  if (agent) {
    const agentId = decodePart(agent[1]!)
    return sources.agentName?.(agentId)?.trim() || 'Leader 配置'
  }
  if (/^\/projects\/?$/.test(path)) return '项目'
  return fallbackPathLabel(path)
}

/** Alias kept for callers that think in terms of the page context label. */
export const resolvePageLabel = pageLabelForRoute

/** Parse a Hub URL (message `viewUrl`) into a route-like shape for labels. */
export function routeLikeFromViewUrl(url: string | null | undefined): PageContextRouteLike {
  const normalized = normalizeViewUrl(url)
  const beforeHash = normalized.split('#')[0] ?? ''
  const path = (beforeHash.split('?')[0] || '/') || '/'
  const fullPath = normalized
  const segments = path.split('/').filter(Boolean).map(decodePart)
  if (segments[0] === 'projects' && segments[1]) {
    const id = segments[1]
    const params: Record<string, string | string[]> = { id }
    if (segments[2] === 'issues' && segments[3]) {
      params.issueId = segments[3]
      return { name: 'project-issue', path, fullPath, params }
    }
    if (segments[2] === 'issues' && !segments[3]) {
      return { name: 'project', path, fullPath, params }
    }
    if (segments[2] === 'playbook') {
      return { name: 'project-playbook', path, fullPath, params }
    }
    if (segments[2] === 'docs') {
      params.path = segments.slice(3)
      return { name: 'project-knowledge', path, fullPath, params }
    }
    if (segments[2] === 'settings') {
      return { name: 'project-settings', path, fullPath, params }
    }
    return { name: 'project', path, fullPath, params }
  }
  if (segments[0] === 'rooms' && segments[1]) {
    return { name: 'leader', path, fullPath, params: { room: segments[1] } }
  }
  if (segments[0] === 'rooms') {
    return { name: 'leaders', path, fullPath, params: {} }
  }
  if (segments[0] === 'agents' && segments[1]) {
    return { name: 'leader-config', path, fullPath, params: { agent: segments[1] } }
  }
  if (segments[0] === 'settings') {
    return { name: 'settings', path, fullPath, params: segments[1] ? { section: segments[1] } : {} }
  }
  if (segments[0] === 'projects') {
    return { name: 'projects', path, fullPath, params: {} }
  }
  return { path, fullPath, params: {} }
}

/** Readable label for a stored/observed Hub URL (message "当时在看"). */
export function pageLabelForUrl(
  url: string | null | undefined,
  sources: PageLabelSources = {},
): string {
  return pageLabelForRoute(routeLikeFromViewUrl(url), sources)
}

/** Readable names for the known `#hash` anchors pages scroll to (page_router `to`). */
const PAGE_ANCHOR_LABELS: Record<string, string> = {
  now: '运行状态',
  model: '模型',
  prompt: '提示词',
  skills: 'Skills',
  tools: '工具与权限',
  team: '团队',
  track: 'Track',
  frame: 'Frame',
  brief: 'Brief',
  handback: 'Handback',
  rollup: 'Rollup',
  proposal: 'Proposal',
}

/** Human label for a known page anchor (`#model` → 模型, `#task-3` → 任务 #3). */
export function pageAnchorLabel(hash: string | null | undefined): string {
  const raw = (hash ?? '').trim().replace(/^#/, '')
  if (!raw) return ''
  let decoded = raw
  try {
    decoded = decodeURIComponent(raw)
  } catch {
    // Keep the raw fragment when it is not valid percent-encoding.
  }
  if (PAGE_ANCHOR_LABELS[decoded]) return PAGE_ANCHOR_LABELS[decoded]
  const task = /^task-(\d+)$/.exec(decoded)
  if (task) return `任务 #${task[1]}`
  return ''
}

/**
 * Page label including the known anchor section, used by CoS page-flip lines
 * ("打开了 小周 · 模型" for `/agents/xiaozhou#model`). Unknown anchors and
 * message anchors keep the base page label only.
 */
export function pageLabelWithAnchor(
  url: string | null | undefined,
  sources: PageLabelSources = {},
): string {
  const base = pageLabelForUrl(url, sources)
  const normalized = normalizeViewUrl(url)
  const hashIndex = normalized.indexOf('#')
  if (hashIndex < 0) return base
  const anchor = pageAnchorLabel(normalized.slice(hashIndex + 1))
  if (!anchor) return base
  return base ? `${base} · ${anchor}` : anchor
}

export const resolvePageLabelFromUrl = pageLabelForUrl
