import {
  matchRouteUrlPath,
  viewRouteLabel,
  type PageContextRouteLike,
  type PageLabelSources,
} from './routeTable'

export type { PageContextRouteLike, PageLabelSources } from './routeTable'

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

function decodePart(value: string): string {
  try {
    return decodeURIComponent(value)
  } catch {
    return value
  }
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
  return viewRouteLabel(route, sources)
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
  const match = matchRouteUrlPath(segments)
  if (match) return { name: match.name, path, fullPath, params: match.params }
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
