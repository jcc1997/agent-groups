import { getCurrentInstance, watch } from 'vue'
import type { Router } from 'vue-router'

/**
 * Shared page-settled convention (T5).
 *
 * Pages report the current route's first-screen result (`ok` or `not_found`)
 * keyed by the exact route `fullPath` (query + hash included). The
 * `page_router` executor waits on that key, so a late load from an old route
 * can never settle a newer navigation.
 */

export type PageSettleStatus = 'ok' | 'not_found'
export type PageSettledState = PageSettleStatus | 'pending' | 'timeout'

export const PAGE_SETTLED_TIMEOUT_MS = 5000
const PAGE_SETTLED_POLL_MS = 20
const MAX_ENTRIES = 200

interface SettledEntry {
  status: PageSettleStatus
  at: number
}

const settled = new Map<string, SettledEntry>()
const listeners = new Set<() => void>()

function notify(): void {
  for (const listener of [...listeners]) listener()
}

/** Normalize a route/path key. String keys are used verbatim (fullPath). */
export function pageSettleKey(route: string | { fullPath?: string; path?: string }): string {
  if (typeof route === 'string') return route || '/'
  return route.fullPath || route.path || '/'
}

/** Report the settled result for one exact route fullPath. */
export function reportPageSettled(
  route: string | { fullPath?: string; path?: string },
  status: PageSettleStatus,
): void {
  const key = pageSettleKey(route)
  if (!key) return
  settled.delete(key)
  settled.set(key, { status, at: Date.now() })
  while (settled.size > MAX_ENTRIES) {
    const oldest = settled.keys().next().value as string | undefined
    if (oldest === undefined) break
    settled.delete(oldest)
  }
  notify()
}

export const markPageSettled = reportPageSettled

/** Remove the settled state for one key (or every key when omitted). */
export function clearPageSettled(route?: string | { fullPath?: string; path?: string }): void {
  if (route === undefined) {
    if (settled.size) settled.clear()
    notify()
    return
  }
  if (settled.delete(pageSettleKey(route))) notify()
}

export const resetPageSettled = clearPageSettled

export function pageSettledStatus(
  route: string | { fullPath?: string; path?: string },
): PageSettleStatus | undefined {
  return settled.get(pageSettleKey(route))?.status
}

export const getPageSettled = pageSettledStatus

export interface WaitForPageSettledOptions {
  timeoutMs?: number
  intervalMs?: number
  signal?: AbortSignal
}

/**
 * Wait for the exact route key to be reported `ok` / `not_found`.
 * Returns `'timeout'` after `timeoutMs` (default 5s) when no report arrives.
 */
export function waitForPageSettled(
  route: string | { fullPath?: string; path?: string },
  options: WaitForPageSettledOptions = {},
): Promise<PageSettledState> {
  const key = pageSettleKey(route)
  const existing = settled.get(key)
  if (existing) return Promise.resolve(existing.status)
  const timeoutMs = Math.max(0, options.timeoutMs ?? PAGE_SETTLED_TIMEOUT_MS)
  if (timeoutMs === 0) return Promise.resolve('timeout')
  if (options.signal?.aborted) return Promise.resolve('timeout')
  const intervalMs = Math.max(1, options.intervalMs ?? PAGE_SETTLED_POLL_MS)

  return new Promise<PageSettledState>((resolve) => {
    let done = false
    let timer: number | null = null
    const deadline = Date.now() + timeoutMs

    const finish = (result: PageSettledState): void => {
      if (done) return
      done = true
      listeners.delete(check)
      if (timer !== null) window.clearTimeout(timer)
      options.signal?.removeEventListener('abort', onAbort)
      resolve(result)
    }
    const onAbort = (): void => finish('timeout')
    const check = (): void => {
      if (done) return
      if (timer !== null) {
        window.clearTimeout(timer)
        timer = null
      }
      const entry = settled.get(key)
      if (entry) {
        finish(entry.status)
        return
      }
      const remaining = deadline - Date.now()
      if (remaining <= 0) {
        finish('timeout')
        return
      }
      timer = window.setTimeout(check, Math.min(intervalMs, remaining))
    }

    listeners.add(check)
    options.signal?.addEventListener('abort', onAbort)
    timer = window.setTimeout(check, Math.min(intervalMs, timeoutMs))
  })
}

/** `null` means "this component does not own the settlement for this route". */
export type PageSettledReport = PageSettledState | null

/**
 * Composable: report this page's settled state for the router's current
 * fullPath whenever the route or state changes. Must be called in setup; works
 * through the installed router (mounted pages always have one).
 */
export function usePageSettled(status: () => PageSettledReport): void {
  const instance = getCurrentInstance()
  const router = instance?.appContext.config.globalProperties.$router as Router | undefined
  if (!router) return
  watch(
    () => [router.currentRoute.value.fullPath, status()] as const,
    ([fullPath, next]) => {
      if (!fullPath || next === null) return
      if (next === 'pending') {
        clearPageSettled(fullPath)
      } else if (next === 'ok' || next === 'not_found') {
        reportPageSettled(fullPath, next)
      }
    },
    // Post-flush: when the route changes, a leaving page instance is unmounted
    // (or its own route watchers settle its new state) before this callback
    // runs, so an old page can never write its status under the new fullPath.
    { immediate: true, flush: 'post' },
  )
}
