import { nextTick } from 'vue'
import type { Router } from 'vue-router'
import { normalizeViewUrl } from './pageContext'
import { isNotFoundRouteName } from './routeTable'
import {
  PAGE_SETTLED_TIMEOUT_MS,
  clearPageSettled,
  pageSettleKey,
  waitForPageSettled,
} from './pageSettled'
import {
  HASH_TARGET_TIMEOUT_MS,
  HASH_TARGET_POLL_MS,
  scrollToHash,
} from './hashScroll'

/**
 * Client-side page_router executor (T5).
 *
 * `ui.navigate` commands arrive in order over SSE and must be executed in
 * strict FIFO order: one navigation + settlement + anchor wait + result POST
 * finishes before the next starts. Duplicate command ids (reconnect/duplicate
 * frames) are ignored.
 */

export type PageRouterAction = 'push' | 'replace' | 'current'
export type PageRouterStatus = 'ok' | 'anchor_missing' | 'not_found' | 'unsaved'

export interface NavigateCommand {
  commandId: string
  action: PageRouterAction
  to: string
}

export interface PageRouterResultBody {
  viewId: string
  status: PageRouterStatus
  url: string
}

/**
 * One push/replace command that actually changed the Boss page. Used by the
 * CoS Chat page-flip record ("打开了 …" + return to `beforeUrl`).
 */
export interface PageNavigationRecord {
  commandId: string
  action: 'push' | 'replace'
  beforeUrl: string
  afterUrl: string
  status: PageRouterStatus
}

export interface PageRouterDeps {
  router: Router
  getViewId: () => string
  hasUnsaved: () => boolean
  reportResult: (commandId: string, body: PageRouterResultBody) => Promise<void> | void
  /** Called after a push/replace whose result URL differs from the previous page. */
  onNavigate?: (record: PageNavigationRecord) => void
  settleTimeoutMs?: number
  anchorTimeoutMs?: number
  intervalMs?: number
  log?: (message: string, error?: unknown) => void
}

export interface PageRouterExecutor {
  enqueue: (raw: unknown) => boolean
  enqueueCommand: (command: NavigateCommand) => boolean
  waitForIdle: () => Promise<void>
  pendingCount: () => number
  isProcessing: () => boolean
}

export const DEFAULT_PAGE_SETTLE_TIMEOUT_MS = PAGE_SETTLED_TIMEOUT_MS
export const DEFAULT_PAGE_ANCHOR_TIMEOUT_MS = HASH_TARGET_TIMEOUT_MS
const MAX_COMMAND_URL_LENGTH = 2048
const MAX_SEEN_COMMANDS = 500

function asRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {}
}

function fieldString(record: Record<string, unknown>, ...keys: string[]): string {
  for (const key of keys) {
    const value = record[key]
    if (typeof value === 'string' && value) return value
  }
  return ''
}

/** Parse a `ui.navigate` SSE payload (inner data; tolerates a wrapped `.data`). */
export function parseNavigateCommand(raw: unknown): NavigateCommand | null {
  const outer = asRecord(raw)
  const candidates = [outer, asRecord(outer.data)]
  for (const record of candidates) {
    const commandId = fieldString(record, 'commandId', 'command_id')
    if (!commandId) continue
    const actionRaw = fieldString(record, 'action') || 'push'
    if (actionRaw !== 'push' && actionRaw !== 'replace' && actionRaw !== 'current') return null
    const toRaw = record.to
    return {
      commandId,
      action: actionRaw,
      to: typeof toRaw === 'string' ? toRaw : '',
    }
  }
  return null
}

/**
 * Validate/strictly normalize a `to` target to a Hub-internal path
 * (mirrors the backend: single `/` start, no `//`, scheme/host/backslash/
 * whitespace/control chars, <=2048 bytes, no `/api` endpoints). Returns
 * `null` for anything external or malformed (caller does not navigate).
 */
export function validatePageRouterTarget(raw: unknown): string | null {
  if (typeof raw !== 'string' || !raw) return null
  if (raw.length > MAX_COMMAND_URL_LENGTH) return null
  for (const char of raw) {
    if (char === '\\') return null
    if (/\s/.test(char) || /[\u0000-\u001f\u007f]/.test(char)) return null
  }
  if (!raw.startsWith('/') || raw.startsWith('//') || raw.includes('//')) return null
  try {
    const parsed = new URL(raw, 'http://hub.local')
    if (parsed.origin !== 'http://hub.local') return null
    if (parsed.username || parsed.password) return null
    if (!parsed.pathname.startsWith('/')) return null
    if (parsed.pathname === '/api' || parsed.pathname.startsWith('/api/')) return null
  } catch {
    return null
  }
  // Keep the raw validated Hub path/serialization; normalizeViewUrl agrees
  // that every accepted value is already a safe internal route URL.
  return normalizeViewUrl(raw) === raw ? raw : null
}

interface ExecutionOutcome {
  status: PageRouterStatus
  url: string
}

export function createPageRouter(deps: PageRouterDeps): PageRouterExecutor {
  const router = deps.router
  const settleTimeoutMs = deps.settleTimeoutMs ?? DEFAULT_PAGE_SETTLE_TIMEOUT_MS
  const anchorTimeoutMs = deps.anchorTimeoutMs ?? DEFAULT_PAGE_ANCHOR_TIMEOUT_MS
  const intervalMs = deps.intervalMs ?? HASH_TARGET_POLL_MS
  const log = deps.log ?? ((message: string, error?: unknown) => {
    if (error === undefined) console.warn(`[page-router] ${message}`)
    else console.warn(`[page-router] ${message}`, error)
  })

  const queue: NavigateCommand[] = []
  const seen = new Set<string>()
  const seenOrder: string[] = []
  let active: Promise<void> | null = null
  let processing = false
  let idleResolvers: Array<() => void> = []

  function currentUrl(): string {
    try {
      const route = router.currentRoute.value
      return normalizeViewUrl(route.fullPath || route.path || '/')
    } catch {
      return '/'
    }
  }

  function remember(commandId: string): boolean {
    if (seen.has(commandId)) return false
    seen.add(commandId)
    seenOrder.push(commandId)
    while (seenOrder.length > MAX_SEEN_COMMANDS) {
      const oldest = seenOrder.shift()
      if (oldest !== undefined) seen.delete(oldest)
    }
    return true
  }

  function validateCommand(command: NavigateCommand): boolean {
    if (!command || typeof command.commandId !== 'string' || !command.commandId) return false
    if (command.action !== 'push' && command.action !== 'replace' && command.action !== 'current') return false
    return true
  }

  async function navigate(action: 'push' | 'replace', target: string): Promise<unknown> {
    if (action === 'replace') return router.replace(target)
    return router.push(target)
  }

  async function execute(command: NavigateCommand): Promise<ExecutionOutcome> {
    if (command.action === 'current') {
      return { status: 'ok', url: currentUrl() }
    }
    if (deps.hasUnsaved()) {
      return { status: 'unsaved', url: currentUrl() }
    }

    const target = validatePageRouterTarget(command.to)
    if (target === null) {
      // Invalid or external target: never navigate away / follow an external link.
      return { status: 'not_found', url: currentUrl() }
    }

    let resolved: ReturnType<Router['resolve']>
    try {
      resolved = router.resolve(target)
    } catch {
      return { status: 'not_found', url: currentUrl() }
    }

    const unknownRoute =
      isNotFoundRouteName(resolved.name) ||
      !resolved.matched ||
      resolved.matched.length === 0
    if (unknownRoute) {
      try {
        await navigate(command.action, target)
        await nextTick()
      } catch (cause) {
        log('navigate to not-found page failed', cause)
      }
      return { status: 'not_found', url: currentUrl() }
    }

    const targetFullPath = resolved.fullPath || target
    const targetKey = pageSettleKey(targetFullPath)
    const currentFullPath = router.currentRoute.value.fullPath
    const sameRoute = pageSettleKey(currentFullPath) === targetKey
    let settleKey = targetKey

    if (!sameRoute) {
      clearPageSettled(targetKey)
      try {
        await navigate(command.action, target)
      } catch (cause) {
        log('navigation failed', cause)
        return { status: 'not_found', url: currentUrl() }
      }
      // A route redirect (e.g. `/` → `/rooms`) settles on the final fullPath.
      settleKey = pageSettleKey(router.currentRoute.value.fullPath)
    }

    const settled = await waitForPageSettled(settleKey, {
      timeoutMs: settleTimeoutMs,
      intervalMs,
    })
    if (settled !== 'ok') {
      // `not_found` means the resource is gone; `timeout` means the page did
      // not finish loading in time — report not_found so the queue never stalls.
      return { status: 'not_found', url: currentUrl() }
    }

    const hash = router.currentRoute.value.hash || resolved.hash || ''
    if (hash) {
      const found = await scrollToHash(hash, {
        timeoutMs: anchorTimeoutMs,
        intervalMs,
      })
      if (!found) return { status: 'anchor_missing', url: currentUrl() }
    }
    return { status: 'ok', url: currentUrl() }
  }

  function startDrain(): void {
    if (active) return
    processing = true
    active = (async () => {
      try {
        while (queue.length) {
          const command = queue.shift()!
          const beforeUrl = command.action === 'current' ? '' : currentUrl()
          let outcome: ExecutionOutcome
          try {
            outcome = await execute(command)
          } catch (cause) {
            log('command execution failed', cause)
            outcome = { status: 'not_found', url: currentUrl() }
          }
          const body: PageRouterResultBody = {
            viewId: deps.getViewId(),
            status: outcome.status,
            url: normalizeViewUrl(outcome.url || currentUrl()),
          }
          if (
            command.action !== 'current' &&
            beforeUrl &&
            body.url &&
            body.url !== beforeUrl
          ) {
            try {
              deps.onNavigate?.({
                commandId: command.commandId,
                action: command.action,
                beforeUrl,
                afterUrl: body.url,
                status: outcome.status,
              })
            } catch (cause) {
              log('onNavigate callback failed', cause)
            }
          }
          try {
            await deps.reportResult(command.commandId, body)
          } catch (cause) {
            log('result POST failed', cause)
          }
        }
      } finally {
        processing = false
        active = null
        if (!queue.length) {
          const resolvers = idleResolvers
          idleResolvers = []
          for (const resolve of resolvers) resolve()
        } else {
          startDrain()
        }
      }
    })()
  }

  function enqueueCommand(command: NavigateCommand): boolean {
    if (!validateCommand(command)) return false
    if (!remember(command.commandId)) return false
    queue.push({ commandId: command.commandId, action: command.action, to: command.to })
    startDrain()
    return true
  }

  function enqueue(raw: unknown): boolean {
    const command = parseNavigateCommand(raw)
    if (!command) return false
    return enqueueCommand(command)
  }

  function waitForIdle(): Promise<void> {
    if (!active && !queue.length && !processing) return Promise.resolve()
    return new Promise<void>((resolve) => {
      idleResolvers.push(resolve)
    })
  }

  return {
    enqueue,
    enqueueCommand,
    waitForIdle,
    pendingCount: () => queue.length + (processing ? 1 : 0),
    isProcessing: () => processing,
  }
}
